//go:build integration

package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/savuerka/ordin/framework"
)

func integrationManager(t *testing.T) *Manager {
	t.Helper()
	dsn := "postgres://ordin:ordin@localhost:54329/ordin_test?sslmode=disable"
	db, err := framework.ConnectPostgres(dsn)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	if _, err := db.SQL().Exec(`DROP TABLE IF EXISTS session_tokens; DROP TABLE IF EXISTS sessions; DROP TABLE IF EXISTS users`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("auth.Migrate: %v", err)
	}
	return NewPostgresManager(db)
}

func TestIntegrationPostgresAuthFlow(t *testing.T) {
	manager := integrationManager(t)
	app := framework.New(framework.WithService(ServiceKey, manager))
	app.Post("/register", RegisterHandler)
	app.Post("/login", LoginHandler)
	app.Get("/me", func(c *framework.Context) error {
		return c.OK(CurrentUser(c))
	}, Required())

	rec := doRequest(t, app, http.MethodPost, "/register",
		`{"email":"pg@test.com","username":"pg","password":"password123"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, app, http.MethodPost, "/login",
		`{"email":"pg@test.com","password":"password123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	cookie := sessionCookie(t, rec)

	rec = doRequest(t, app, http.MethodGet, "/me", "", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "pg@test.com") {
		t.Fatalf("me: %d %s", rec.Code, rec.Body.String())
	}

	// Raw token must not be stored.
	var count int
	db := manager.Store().(*PostgresStore).db
	if err := db.SQL().QueryRowContext(context.Background(),
		`SELECT count(*) FROM sessions WHERE token_hash = $1`, cookie.Value).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("raw token found in sessions table")
	}
}
