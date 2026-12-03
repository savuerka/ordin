//go:build integration

package framework

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

type integrationUser struct {
	ID        int64     `db:"id,omitempty"`
	Email     string    `db:"email"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
}

func integrationDB(t *testing.T) *DB {
	t.Helper()
	dsn := getenv("DATABASE_URL", "postgres://ordin:ordin@localhost:54329/ordin_test?sslmode=disable")
	db, err := ConnectPostgres(dsn)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	if _, err := db.SQL().Exec(`DROP TABLE IF EXISTS integration_users;
		CREATE TABLE integration_users (
			id BIGSERIAL PRIMARY KEY,
			email TEXT NOT NULL,
			name TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestIntegrationQueryBuilderCRUD(t *testing.T) {
	db := integrationDB(t)
	defer db.Close()
	ctx := context.Background()

	users := Repo[integrationUser](db, "integration_users")
	for _, u := range []integrationUser{
		{Email: "a@test.com", Name: "Alice"},
		{Email: "b@test.com", Name: "Bob"},
	} {
		if err := users.Create(ctx, u); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	all, err := users.OrderBy("id").All(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("all: %v len=%d", err, len(all))
	}

	// First with a column subset: scanRow must map by column names,
	// not by struct field order (regression test).
	var first integrationUser
	err = db.Table("integration_users").Select("name", "id").Where("email = ?", "a@test.com").First(ctx, &first)
	if err != nil {
		t.Fatalf("first with subset: %v", err)
	}
	if first.Name != "Alice" || first.ID == 0 || first.Email != "" {
		t.Fatalf("wrong mapping: %+v", first)
	}

	// First with no match returns sql.ErrNoRows.
	err = db.Table("integration_users").Where("email = ?", "nobody@test.com").First(ctx, &first)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows, got %v", err)
	}

	// Update.
	if err := db.Table("integration_users").Where("email = ?", "b@test.com").Update(ctx, map[string]any{"name": "Bobby"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	updated, err := Repo[integrationUser](db, "integration_users").Where("email = ?", "b@test.com").First(ctx)
	if err != nil || updated.Name != "Bobby" {
		t.Fatalf("after update: %+v %v", updated, err)
	}

	// Delete.
	if err := db.Table("integration_users").Where("email = ?", "a@test.com").Delete(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	remaining, err := users.All(ctx)
	if err != nil || len(remaining) != 1 {
		t.Fatalf("after delete: %v len=%d", err, len(remaining))
	}
}
