package authz

import (
	"strings"
	"testing"
)

func TestBuildQuerySingleUnion(t *testing.T) {
	policy := New("view-document").
		Allow(Owner("documents", "owner_id")).
		Allow(Member("document_members", "document_id", "user_id")).
		Allow(GroupMember("document_groups", "document_id", "group_id"))

	query, err := policy.buildQuery()
	if err != nil {
		t.Fatal(err)
	}

	// One query, one round trip: all conditions live in a single EXISTS.
	if !strings.HasPrefix(query, "SELECT EXISTS") {
		t.Fatalf("expected a single EXISTS query, got:\n%s", query)
	}
	if strings.Count(query, "UNION ALL") != 2 {
		t.Fatalf("expected 3 branches joined by UNION ALL:\n%s", query)
	}
	for _, want := range []string{
		"SELECT 1 FROM documents WHERE id = $1 AND owner_id = $2",
		"SELECT 1 FROM document_members WHERE document_id = $1 AND user_id = $2",
		"JOIN group_members gm ON gm.group_id = a.group_id",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("query must contain %q:\n%s", want, query)
		}
	}
}

func TestPublicPolicy(t *testing.T) {
	policy := New("view").Allow(Public()).Allow(Owner("documents", "owner_id"))
	if !policy.IsPublic() {
		t.Fatal("policy with Public() must be public")
	}
	if New("x").Allow(Owner("documents", "owner_id")).IsPublic() {
		t.Fatal("policy without Public() must not be public")
	}
}

func TestPublicOnlyPolicyHasNoSQL(t *testing.T) {
	query, err := New("view").Allow(Public()).buildQuery()
	if err != nil || query != "" {
		t.Fatalf("public-only policy needs no SQL: %q %v", query, err)
	}
}

func TestIdentifierInjectionRejected(t *testing.T) {
	_, err := New("evil").Allow(Owner("documents; DROP TABLE users;--", "owner_id")).buildQuery()
	if err == nil {
		t.Fatal("malicious identifiers must be rejected")
	}
	_, err = New("evil").Allow(Member("docs", "id = $1 OR true --", "user_id")).buildQuery()
	if err == nil {
		t.Fatal("malicious column names must be rejected")
	}
}

func TestEmptyPolicyFails(t *testing.T) {
	if _, err := New("empty").buildQuery(); err == nil {
		t.Fatal("empty policy must error")
	}
}
