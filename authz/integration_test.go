//go:build integration

package authz

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/savuerka/ordin/auth"
	"github.com/savuerka/ordin/framework"
)

// setup creates: users alice(1)/bob(2)/carol(3), a group with carol, and
// documents exercising every policy branch.
func setupAuthzFixture(t *testing.T, db *framework.DB) {
	t.Helper()
	_, err := db.SQL().Exec(`
		DROP TABLE IF EXISTS document_groups, document_members, documents, group_members, groups, session_tokens, sessions, users;
		CREATE TABLE users (
			id BIGSERIAL PRIMARY KEY, email TEXT NOT NULL UNIQUE, username TEXT NOT NULL DEFAULT '',
			password_hash TEXT NOT NULL, is_active BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE TABLE sessions (
			id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE, expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(), ip TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '');
		CREATE TABLE session_tokens (
			session_id BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE, expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE TABLE documents (id BIGSERIAL PRIMARY KEY, owner_id BIGINT NOT NULL, is_public BOOLEAN NOT NULL DEFAULT FALSE);
		CREATE TABLE document_members (document_id BIGINT NOT NULL, user_id BIGINT NOT NULL);
		CREATE TABLE groups (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE group_members (group_id BIGINT NOT NULL, user_id BIGINT NOT NULL);
		CREATE TABLE document_groups (document_id BIGINT NOT NULL, group_id BIGINT NOT NULL);

		INSERT INTO users (id, email, username, password_hash) VALUES
			(1, 'alice@test.com', 'alice', 'x'), (2, 'bob@test.com', 'bob', 'x'), (3, 'carol@test.com', 'carol', 'x');
		SELECT setval('users_id_seq', 3);

		-- doc 1: alice owns it; bob is a member; group 10 (carol) has access.
		-- doc 3 is explicitly public; docs 1 and 2 are private.
		INSERT INTO documents (id, owner_id, is_public) VALUES
			(1, 1, FALSE), (2, 2, FALSE), (3, 2, TRUE);
		SELECT setval('documents_id_seq', 3);
		INSERT INTO document_members (document_id, user_id) VALUES (1, 2);
		INSERT INTO groups (id, name) VALUES (10, 'editors');
		SELECT setval('groups_id_seq', 10);
		INSERT INTO group_members (group_id, user_id) VALUES (10, 3);
		INSERT INTO document_groups (document_id, group_id) VALUES (1, 10);
	`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationPolicyBranches(t *testing.T) {
	dsn := "postgres://ordin:ordin@localhost:54329/ordin_test?sslmode=disable"
	db, err := framework.ConnectPostgres(dsn)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	defer db.Close()

	setupAuthzFixture(t, db)
	manager := auth.NewPostgresManager(db)

	// Sessions for bob (member), carol (group), alice (owner).
	login := func(email string) *http.Cookie {
		t.Helper()
		app := framework.New(framework.WithService(auth.ServiceKey, manager))
		app.Post("/login", auth.LoginHandler)
		// Directly create users with known passwords through the manager.
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"`+email+`","password":"password123"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s: %d %s", email, rec.Code, rec.Body.String())
		}
		for _, cookie := range rec.Result().Cookies() {
			if cookie.Name == "ordin_session" {
				return cookie
			}
		}
		t.Fatalf("no session cookie for %s", email)
		return nil
	}

	// Re-create users with real password hashes.
	for _, email := range []string{"alice@test.com", "bob@test.com", "carol@test.com"} {
		if _, err := db.SQL().Exec(`UPDATE users SET password_hash = $1 WHERE email = $2`,
			mustHash(t, manager, "password123"), email); err != nil {
			t.Fatal(err)
		}
	}
	aliceC, bobC, carolC := login("alice@test.com"), login("bob@test.com"), login("carol@test.com")
	alice, bob, carol := &aliceC, &bobC, &carolC
	anon := (*http.Cookie)(nil)

	policy := New("view-document").
		Allow(Owner("documents", "owner_id")).
		Allow(Member("document_members", "document_id", "user_id")).
		Allow(GroupMember("document_groups", "document_id", "group_id"))

	app := framework.New(framework.WithService(auth.ServiceKey, manager))
	app.Get("/documents/{id}", func(c *framework.Context) error {
		return c.Text(200, "document "+c.Param("id"))
	}, auth.Optional(), Require(db, policy))

	// get follows session rotation: the fresh cookie from each response
	// replaces the stored one.
	get := func(target string, cookie **http.Cookie) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if *cookie != nil {
			req.AddCookie(*cookie)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		for _, fresh := range rec.Result().Cookies() {
			if fresh.Name == "ordin_session" && fresh.Value != "" {
				*cookie = fresh
			}
		}
		return rec.Code
	}

	// Branch 1: owner.
	if code := get("/documents/1", alice); code != http.StatusOK {
		t.Errorf("owner: expected 200, got %d", code)
	}
	// Branch 2: member.
	if code := get("/documents/1", bob); code != http.StatusOK {
		t.Errorf("member: expected 200, got %d", code)
	}
	// Branch 3: group member.
	if code := get("/documents/1", carol); code != http.StatusOK {
		t.Errorf("group member: expected 200, got %d", code)
	}
	// Deny: carol has no access to doc 2.
	if code := get("/documents/2", carol); code != http.StatusForbidden {
		t.Errorf("no access: expected 403, got %d", code)
	}
	// Anonymous without Public() -> 401.
	if code := get("/documents/1", &anon); code != http.StatusUnauthorized {
		t.Errorf("anonymous: expected 401, got %d", code)
	}

	// Branch 4: only a resource row marked is_public lets anonymous through.
	publicPolicy := New("view-public").
		Allow(Public("documents", "is_public")).
		Allow(Owner("documents", "owner_id"))
	app.Get("/public/{id}", func(c *framework.Context) error {
		return c.Text(200, "ok")
	}, auth.Optional(), Require(db, publicPolicy))

	if code := get("/public/3", &anon); code != http.StatusOK {
		t.Errorf("public anonymous: expected 200, got %d", code)
	}
	if code := get("/public/1", &anon); code != http.StatusForbidden {
		t.Errorf("private anonymous: expected 403, got %d", code)
	}
}

func mustHash(t *testing.T, manager *auth.Manager, password string) string {
	t.Helper()
	hash, err := manager.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}
