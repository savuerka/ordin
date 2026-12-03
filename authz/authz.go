// Package authz provides composable, SQL-efficient authorization policies
// for ORDIN applications.
//
// A policy combines access conditions that are evaluated with a single SQL
// query (UNION of all conditions), e.g. a document is visible when it is
// public, the user owns it, the user is a member, or the user belongs to an
// allowed group:
//
//	policy := authz.New("view-document").
//	    Allow(authz.Public("documents", "is_public")).
//	    Allow(authz.Owner("documents", "owner_id")).
//	    Allow(authz.Member("document_members", "document_id", "user_id")).
//	    Allow(authz.GroupMember("document_groups", "document_id", "group_id"))
//
//	app.Get("/documents/{id}", authz.Require(db, policy), ShowDocument)
package authz

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/savuerka/ordin/auth"
	"github.com/savuerka/ordin/framework"
)

// Condition is one access rule of a policy. SQL conditions receive the
// resource id as $1 and the user id as $2.
type Condition interface {
	// public reports whether anonymous users may satisfy this condition.
	public() bool
	// unconditional reports whether the condition allows every request without
	// a database check.
	unconditional() bool
	// sql returns a SELECT-fragment yielding at least one row on access,
	// or "" for non-SQL conditions.
	sql() (string, error)
}

type publicCondition struct {
	table        string
	idColumn     string
	publicColumn string
	err          error
}

func (publicCondition) public() bool        { return true }
func (publicCondition) unconditional() bool { return false }
func (c publicCondition) sql() (string, error) {
	if c.err != nil {
		return "", c.err
	}
	if err := checkIdentifiers(c.table, c.idColumn, c.publicColumn); err != nil {
		return "", err
	}
	return fmt.Sprintf("SELECT 1 FROM %s WHERE %s = $1 AND %s = TRUE", c.table, c.idColumn, c.publicColumn), nil
}

// Public allows access only when the resource row is marked public. Accepted
// forms are Public(table, publicColumn) (resource id column defaults to "id")
// and Public(table, idColumn, publicColumn).
//
// Public() without arguments used to allow every resource and was unsafe. It
// now produces a policy configuration error. Use Everyone() when unconditional
// public access is explicitly intended.
func Public(parts ...string) Condition {
	switch len(parts) {
	case 2:
		return publicCondition{table: parts[0], idColumn: "id", publicColumn: parts[1]}
	case 3:
		return publicCondition{table: parts[0], idColumn: parts[1], publicColumn: parts[2]}
	default:
		return publicCondition{err: errors.New("Public requires table and public column; use Everyone for unconditional access")}
	}
}

type everyoneCondition struct{}

func (everyoneCondition) public() bool         { return true }
func (everyoneCondition) unconditional() bool  { return true }
func (everyoneCondition) sql() (string, error) { return "", nil }

// Everyone explicitly allows every request without a database check.
func Everyone() Condition {
	return everyoneCondition{}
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

func (sqlCondition) public() bool        { return false }
func (sqlCondition) unconditional() bool { return false }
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

// IsPublic reports whether the policy has a condition that an anonymous user
// may satisfy. It does not imply unconditional access: Public(...) still
// checks the resource row in the database.
func (p *Policy) IsPublic() bool {
	for _, condition := range p.conditions {
		if condition.public() {
			return true
		}
	}
	return false
}

// IsUnconditional reports whether the policy contains Everyone().
func (p *Policy) IsUnconditional() bool {
	for _, condition := range p.conditions {
		if condition.unconditional() {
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
// query. Anonymous requests may proceed only when the policy includes a
// Public(...) resource condition or Everyone(); otherwise they get 401.
// Authenticated users without access get 403.
func Require(db *framework.DB, policy *Policy, options ...RequireOption) framework.Middleware {
	cfg := requireConfig{paramName: "id"}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}

	var query string
	var compileErr error
	if policy != nil && !policy.IsUnconditional() {
		query, compileErr = policy.buildQuery()
	}

	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			if policy == nil {
				return c.Error(framework.Internal(errors.New("authz policy is not configured")))
			}
			if compileErr != nil {
				return c.Error(framework.Internal(compileErr))
			}

			user := auth.CurrentUser(c)
			if user == nil && !policy.IsPublic() {
				return c.Unauthorized("authentication required")
			}
			if policy.IsUnconditional() {
				return next(c)
			}
			if db == nil {
				return c.Error(framework.Internal(errors.New("authz database is not configured")))
			}

			resourceID := c.Param(cfg.paramName)
			if resourceID == "" {
				return c.Error(framework.Internal(fmt.Errorf("authz: route parameter %q is missing", cfg.paramName)))
			}
			if query == "" {
				return c.Forbidden("access denied")
			}

			var userID any
			if user != nil {
				userID = user.ID
			}
			var allowed bool
			if err := db.SQL().QueryRowContext(c.Ctx(), query, resourceID, userID).Scan(&allowed); err != nil {
				return fmt.Errorf("authz: policy %q check failed: %w", policy.Name(), err)
			}
			if !allowed {
				return c.Forbidden("access denied")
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
