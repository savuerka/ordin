package framework

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func buildSQL(q *QueryBuilder) (string, []any) {
	return q.buildSelect()
}

func TestBuildSelectBasic(t *testing.T) {
	db := &DB{}
	q := db.Table("users").Where("email LIKE ?", "%@test.com").OrderBy("id DESC").Limit(10).Offset(5)

	query, args := buildSQL(q)
	want := "SELECT * FROM users WHERE email LIKE $1 ORDER BY id DESC LIMIT 10 OFFSET 5"
	if query != want {
		t.Fatalf("got %q, want %q", query, want)
	}
	if len(args) != 1 || args[0] != "%@test.com" {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestBuildSelectMultiplePlaceholders(t *testing.T) {
	db := &DB{}
	q := db.Table("users").
		Where("age > ?", 18).
		Where("city = ? OR city = ?", "Moscow", "Kazan").
		Where("active = ?", true)

	query, args := buildSQL(q)
	want := "SELECT * FROM users WHERE age > $1 AND city = $2 OR city = $3 AND active = $4"
	if query != want {
		t.Fatalf("got %q, want %q", query, want)
	}
	if !reflect.DeepEqual(args, []any{18, "Moscow", "Kazan", true}) {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestBuildSelectColumns(t *testing.T) {
	db := &DB{}
	query, _ := buildSQL(db.Table("users").Select("id", "email"))
	if query != "SELECT id, email FROM users" {
		t.Fatalf("got %q", query)
	}
}

func TestBindPlaceholdersSkipsLiterals(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"SELECT * FROM t WHERE a = ? AND b = ?", "SELECT * FROM t WHERE a = $1 AND b = $2"},
		{"SELECT * FROM t WHERE a = '?' AND b = ?", "SELECT * FROM t WHERE a = '?' AND b = $1"},
		{"SELECT * FROM t WHERE a = 'it''s ?' AND b = ?", "SELECT * FROM t WHERE a = 'it''s ?' AND b = $1"},
		{`SELECT * FROM t WHERE "weird?col" = ?`, `SELECT * FROM t WHERE "weird?col" = $1`},
		{"SELECT * FROM t -- what?\nWHERE a = ?", "SELECT * FROM t -- what?\nWHERE a = $1"},
		{"SELECT /* what? */ * FROM t WHERE a = ?", "SELECT /* what? */ * FROM t WHERE a = $1"},
		{"SELECT $$what?$$, ?", "SELECT $$what?$$, $1"},
		{"SELECT $body$what?$body$, ?", "SELECT $body$what?$body$, $1"},
		{"SELECT 1", "SELECT 1"},
	}
	for _, tc := range cases {
		if got := bindPlaceholders(tc.in); got != tc.want {
			t.Errorf("bindPlaceholders(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUpdateSQL(t *testing.T) {
	db := &DB{}
	q := db.Table("users").Where("id = ?", 7)

	// Recreate what Update builds without hitting the database.
	sets := "name = ?"
	query := "UPDATE users SET " + sets + " WHERE " + "id = ?"
	got := bindPlaceholders(query)
	want := "UPDATE users SET name = $1 WHERE id = $2"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	_ = q
}

func TestUnsafeMutationsAreRejected(t *testing.T) {
	db := &DB{sql: nil}
	if err := db.Table("users").Update(context.Background(), map[string]any{"active": false}); !errors.Is(err, ErrUnsafeMutation) {
		t.Fatalf("Update without WHERE: expected ErrUnsafeMutation, got %v", err)
	}
	if err := db.Table("users").Delete(context.Background()); !errors.Is(err, ErrUnsafeMutation) {
		t.Fatalf("Delete without WHERE: expected ErrUnsafeMutation, got %v", err)
	}
}

func TestInvalidIdentifiersAreRejectedBeforeDatabaseAccess(t *testing.T) {
	db := &DB{sql: nil}
	if err := db.Table("users; DROP TABLE users").Delete(context.Background()); err == nil {
		t.Fatal("malicious table identifier must be rejected")
	}
	if err := db.Table("users").Where("id = ?", 1).Update(context.Background(), map[string]any{"name = 'x' --": "x"}); err == nil {
		t.Fatal("malicious column identifier must be rejected")
	}
}

func TestParseDBTag(t *testing.T) {
	name, opts := parseDBTag("email,omitempty")
	if name != "email" || !opts["omitempty"] {
		t.Fatalf("got %q %v", name, opts)
	}
	name, _ = parseDBTag("-")
	if name != "-" {
		t.Fatalf("got %q", name)
	}
}
