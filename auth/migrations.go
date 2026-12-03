package auth

import (
	"context"
	"embed"

	"github.com/savuerka/ordin/framework"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Migrate creates the auth tables (users, sessions) if they do not exist.
// It is idempotent and safe to call on every application start.
func Migrate(db *framework.DB) error {
	content, err := migrationsFS.ReadFile("migrations/001_auth.sql")
	if err != nil {
		return err
	}
	_, err = db.SQL().ExecContext(context.Background(), string(content))
	return err
}

// MustMigrate is like Migrate but panics on error.
func MustMigrate(db *framework.DB) {
	if err := Migrate(db); err != nil {
		panic(err)
	}
}
