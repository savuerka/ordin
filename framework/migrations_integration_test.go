//go:build integration

package framework

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrationMigratorChecksumAndAtomicity(t *testing.T) {
	db := integrationDB(t)
	defer db.Close()
	ctx := context.Background()
	if _, err := db.SQL().Exec(`DROP TABLE IF EXISTS migration_atomic_test; DELETE FROM migrations WHERE name IN ('901_create_atomic.sql', '902_broken.sql')`); err != nil {
		// The migrations table may not exist on the first run.
		_, _ = db.SQL().Exec(`DROP TABLE IF EXISTS migration_atomic_test`)
	}

	dir := t.TempDir()
	goodPath := filepath.Join(dir, "901_create_atomic.sql")
	goodSQL := `CREATE TABLE migration_atomic_test (id BIGINT PRIMARY KEY);`
	if err := os.WriteFile(goodPath, []byte(goodSQL), 0o600); err != nil {
		t.Fatal(err)
	}

	migrator := NewMigrator(db)
	if err := migrator.Run(ctx, dir); err != nil {
		t.Fatalf("first migration run: %v", err)
	}
	if err := migrator.Run(ctx, dir); err != nil {
		t.Fatalf("idempotent migration run: %v", err)
	}

	// Editing an already-applied migration must fail instead of silently
	// accepting schema drift.
	if err := os.WriteFile(goodPath, []byte(goodSQL+"\n-- changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrator.Run(ctx, dir); err == nil || !strings.Contains(err.Error(), "checksum changed") {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}

	// A failed migration and its tracking row are rolled back together.
	if _, err := db.SQL().Exec(`DELETE FROM migrations WHERE name = '901_create_atomic.sql'; DROP TABLE migration_atomic_test`); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(goodPath); err != nil {
		t.Fatal(err)
	}
	brokenPath := filepath.Join(dir, "902_broken.sql")
	brokenSQL := `CREATE TABLE migration_atomic_test (id BIGINT PRIMARY KEY); THIS IS NOT SQL;`
	if err := os.WriteFile(brokenPath, []byte(brokenSQL), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrator.Run(ctx, dir); err == nil {
		t.Fatal("broken migration must fail")
	}

	var tableExists bool
	if err := db.SQL().QueryRow(`SELECT to_regclass('public.migration_atomic_test') IS NOT NULL`).Scan(&tableExists); err != nil {
		t.Fatal(err)
	}
	if tableExists {
		t.Fatal("failed migration left its table behind")
	}
	var tracked bool
	if err := db.SQL().QueryRow(`SELECT EXISTS (SELECT 1 FROM migrations WHERE name = '902_broken.sql')`).Scan(&tracked); err != nil {
		t.Fatal(err)
	}
	if tracked {
		t.Fatal("failed migration was recorded as applied")
	}
}
