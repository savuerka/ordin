// Package authz provides composable, SQL-efficient authorization policies
// for ORDIN applications.
//
// A policy combines access conditions that are evaluated with a single SQL
// query (UNION of all conditions), e.g. a document is visible when it is
// public, the user owns it, the user is a member, or the user belongs to an
// allowed group:
//
//	policy := authz.New("view-document").
//	    Allow(authz.Public()).
//	    Allow(authz.Owner("documents", "owner_id")).
//	    Allow(authz.Member("document_members", "document_id", "user_id")).
//	    Allow(authz.GroupMember("document_groups", "document_id", "group_id"))
//
//	app.Get("/documents/{id}", authz.Require(db, policy), ShowDocument)
package authz

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/savuerka/ordin/auth"
	"github.com/savuerka/ordin/framework"
)

// Condition is one access rule of a policy. SQL conditions receive the
// resource id as $1 and the user id as $2.
type Condition interface {
	// public reports whether the condition allows anonymous access.
	public() bool
	// sql returns a SELECT-fragment yielding at least one row on access,
	// or "" for non-SQL conditions.
	sql() (string, error)
}

type publicCondition struct{}

func (publicCondition) public() bool { return true }
func (publicCondition) sql() (string, error) {
	return "", nil
}

// Public allows everyone, including anonymous requests.
func Public() Condition {
	return publicCondition{}
}

// Owner allows the owner of the resource row:
// SELECT ... FROM table WHERE id = $1 AND ownerColumn = $2
func Owner(table, ownerColumn string) Condition {
	return sqlCondition(func() (string, error) {
		if err := checkIdentifiers(table, ownerColumn); err != nil {
			return "", err
		}
		return fmt.Sprintf("SELECT 1 FROM %s WHERE id = $1 AND %s = $2", table, ownerColumn), nil
	})
}

// Member allows users listed in a membership table:
// SELECT ... FROM table WHERE resourceColumn = $1 AND userColumn = $2
func Member(table, resourceColumn, userColumn string) Condition {
	return sqlCondition(func() (string, error) {
		if err := checkIdentifiers(table, resourceColumn, userColumn); err != nil {
			return "", err
		}
		return fmt.Sprintf("SELECT 1 FROM %s WHERE %s = $1 AND %s = $2", table, resourceColumn, userColumn), nil
	})
}

// GroupMember allows users whose group is linked to the resource. It joins
// the access table with the conventional membership table group_members
// (group_id, user_id):
//
//	SELECT 1 FROM accessTable a
//	JOIN group_members gm ON gm.group_id = a.groupColumn
//	WHERE a.resourceColumn = $1 AND gm.user_id = $2
//
// Use GroupMemberVia when your membership table differs.
func GroupMember(accessTable, resourceColumn, groupColumn string) Condition {
	return GroupMemberVia(accessTable, resourceColumn, groupColumn, "group_members", "group_id", "user_id")
}

// GroupMemberVia is GroupMember with an explicit membership table and columns.
func GroupMemberVia(accessTable, resourceColumn, groupColumn, membershipTable, membershipGroupColumn, membershipUserColumn string) Condition {
	return sqlCondition(func() (string, error) {
		if err := checkIdentifiers(accessTable, resourceColumn, groupColumn, membershipTable, membershipGroupColumn, membershipUserColumn); err != nil {
			return "", err
		}
		return fmt.Sprintf(
			"SELECT 1 FROM %s a JOIN %s gm ON gm.%s = a.%s WHERE a.%s = $1 AND gm.%s = $2",
			accessTable, membershipTable, membershipGroupColumn, groupColumn, resourceColumn, membershipUserColumn,
		), nil
	})
}

type sqlCondition func() (string, error)

func (sqlCondition) public() bool { return false }
func (c sqlCondition) sql() (string, error) {
	return c()
}

// Policy is a named set of access conditions combined with OR.
type Policy struct {
	name       string
	conditions []Condition
}

// New creates an empty policy.
func New(name string) *Policy {
	return &Policy{name: name}
}

// Allow adds a condition. Conditions are OR-ed together.
func (p *Policy) Allow(condition Condition) *Policy {
	if condition != nil {
		p.conditions = append(p.conditions, condition)
	}
	return p
}

// Name returns the policy name (used in error messages and logs).
func (p *Policy) Name() string {
	return p.name
}

// IsPublic reports whether the policy allows anonymous access.
func (p *Policy) IsPublic() bool {
	for _, condition := range p.conditions {
		if condition.public() {
			return true
		}
	}
	return false
}

// buildQuery assembles the single EXISTS query for all SQL conditions.
// Returns "" when the policy has no SQL conditions.
func (p *Policy) buildQuery() (string, error) {
	if len(p.conditions) == 0 {
		return "", fmt.Errorf("authz: policy %q has no conditions", p.name)
	}

	fragments := make([]string, 0, len(p.conditions))
	for _, condition := range p.conditions {
		fragment, err := condition.sql()
		if err != nil {
			return "", fmt.Errorf("authz: policy %q: %w", p.name, err)
		}
		if fragment != "" {
			fragments = append(fragments, fragment)
		}
	}
	if len(fragments) == 0 {
		return "", nil
	}
	return "SELECT EXISTS (SELECT 1 FROM (\n" + strings.Join(fragments, "\nUNION ALL\n") + "\n) access_check LIMIT 1)", nil
}

// RequireOption tunes the Require middleware.
type RequireOption func(*requireConfig)

type requireConfig struct {
	paramName string
}

// WithParamName sets the route parameter carrying the resource id
// (default "id").
func WithParamName(name string) RequireOption {
	return func(cfg *requireConfig) { cfg.paramName = name }
}

// Require returns a middleware enforcing the policy for the resource id taken
// from the route parameter. All conditions are checked with a single SQL
// query. Anonymous requests pass only when the policy includes Public();
// otherwise they get 401. Authenticated users without access get 403.
func Require(db *framework.DB, policy *Policy, options ...RequireOption) framework.Middleware {
	cfg := requireConfig{paramName: "id"}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}

	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			if policy == nil {
				return c.Error(http.StatusInternalServerError, "authz policy is not configured")
			}

			user := auth.CurrentUser(c)

			// Anonymous access: only when the policy is public.
			if user == nil {
				if policy.IsPublic() {
					return next(c)
				}
				return c.Unauthorized("authentication required")
			}

			// Public policies short-circuit without a database round trip.
			if policy.IsPublic() {
				return next(c)
			}

			if db == nil {
				return c.Error(http.StatusInternalServerError, "authz database is not configured")
			}
			resourceID := c.Param(cfg.paramName)
			if resourceID == "" {
				return c.Error(http.StatusInternalServerError, fmt.Sprintf("authz: route parameter %q is missing", cfg.paramName))
			}

			query, err := policy.buildQuery()
			if err != nil {
				return err
			}
			if query == "" {
				return c.Error(http.StatusForbidden, "access denied")
			}

			var allowed bool
			if err := db.SQL().QueryRowContext(c.Ctx(), query, resourceID, user.ID).Scan(&allowed); err != nil {
				return fmt.Errorf("authz: policy %q check failed: %w", policy.Name(), err)
			}
			if !allowed {
				return c.Error(http.StatusForbidden, "access denied")
			}
			return next(c)
		}
	}
}

var identifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

func checkIdentifiers(names ...string) error {
	for _, name := range names {
		if !identifierPattern.MatchString(name) {
			return errors.New("invalid SQL identifier: " + name)
		}
	}
	return nil
}
