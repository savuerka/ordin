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
	policy := New("view").Allow(Public("documents", "is_public")).Allow(Owner("documents", "owner_id"))
	if !policy.IsPublic() {
		t.Fatal("policy with Public(...) must permit anonymous evaluation")
	}
	if policy.IsUnconditional() {
		t.Fatal("resource Public(...) must still require a database check")
	}
	if New("x").Allow(Owner("documents", "owner_id")).IsPublic() {
		t.Fatal("policy without Public(...) must not be public")
	}
}

func TestPublicConditionProducesSQL(t *testing.T) {
	query, err := New("view").Allow(Public("documents", "is_public")).buildQuery()
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT 1 FROM documents WHERE id = $1 AND is_public = TRUE"
	if !strings.Contains(query, want) {
		t.Fatalf("public resource condition missing from query: %s", query)
	}
}

func TestPublicWithoutResourceIsRejected(t *testing.T) {
	if _, err := New("unsafe").Allow(Public()).buildQuery(); err == nil {
		t.Fatal("Public() without a resource must fail closed")
	}
}

func TestEveryoneIsExplicitlyUnconditional(t *testing.T) {
	policy := New("open").Allow(Everyone())
	if !policy.IsPublic() || !policy.IsUnconditional() {
		t.Fatal("Everyone() must explicitly allow all requests")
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
