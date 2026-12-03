package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/savuerka/ordin/framework"
)

// --- in-memory store for tests ---

type failingSessionStore struct {
	*memoryStore
	err error
}

func (s *failingSessionStore) SessionByTokenHash(context.Context, string) (*Session, error) {
	return nil, s.err
}

type memoryToken struct {
	sessionID int64
	expiresAt time.Time
}

type memoryStore struct {
	mu       sync.Mutex
	users    map[int64]*User
	sessions map[int64]*Session
	tokens   map[string]memoryToken
	nextUID  int64
	nextSID  int64
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		users:    map[int64]*User{},
		sessions: map[int64]*Session{},
		tokens:   map[string]memoryToken{},
	}
}

func (s *memoryStore) CreateUser(_ context.Context, user *User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.users {
		if existing.Email == user.Email {
			return ErrEmailTaken
		}
	}
	s.nextUID++
	user.ID = s.nextUID
	user.CreatedAt = time.Now()
	copied := *user
	s.users[user.ID] = &copied
	return nil
}

func (s *memoryStore) UserByEmail(_ context.Context, email string) (*User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, user := range s.users {
		if user.Email == email {
			copied := *user
			return &copied, nil
		}
	}
	return nil, ErrUserNotFound
}

func (s *memoryStore) UserByID(_ context.Context, id int64) (*User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	copied := *user
	return &copied, nil
}

func (s *memoryStore) CreateSession(_ context.Context, session *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextSID++
	session.ID = s.nextSID
	session.CreatedAt = time.Now()
	copied := *session
	s.sessions[session.ID] = &copied
	s.tokens[session.TokenHash] = memoryToken{sessionID: session.ID, expiresAt: session.ExpiresAt}
	return nil
}

func (s *memoryStore) SessionByTokenHash(_ context.Context, tokenHash string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, ok := s.tokens[tokenHash]
	if !ok || time.Now().After(token.expiresAt) {
		return nil, ErrSessionNotFound
	}
	session, ok := s.sessions[token.sessionID]
	if !ok {
		return nil, ErrSessionNotFound
	}
	copied := *session
	copied.TokenHash = tokenHash
	return &copied, nil
}

func (s *memoryStore) RotateSessionToken(_ context.Context, id int64, oldTokenHash, newTokenHash string, expiresAt time.Time, gracePeriod time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[id]
	if !ok {
		return ErrSessionNotFound
	}
	old, ok := s.tokens[oldTokenHash]
	if !ok || old.sessionID != id {
		return ErrSessionNotFound
	}
	old.expiresAt = time.Now().Add(gracePeriod)
	s.tokens[oldTokenHash] = old
	s.tokens[newTokenHash] = memoryToken{sessionID: id, expiresAt: expiresAt}
	session.TokenHash = newTokenHash
	session.ExpiresAt = expiresAt
	return nil
}

func (s *memoryStore) DeleteSession(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
	for hash, token := range s.tokens {
		if token.sessionID == id {
			delete(s.tokens, hash)
		}
	}
	return nil
}

func (s *memoryStore) DeleteExpiredSessions(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, session := range s.sessions {
		if now.After(session.ExpiresAt) {
			delete(s.sessions, id)
			for hash, token := range s.tokens {
				if token.sessionID == id {
					delete(s.tokens, hash)
				}
			}
		}
	}
	return nil
}

// --- test app ---

func testApp(store Store) *framework.App {
	manager := NewManager(store)
	return framework.New(
		framework.WithService(ServiceKey, manager),
	)
}

func doRequest(t *testing.T, app *framework.App, method, target, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return run(app, newJSONRequest(method, target, body, cookies...))
}

func newJSONRequest(method, target, body string, cookies ...*http.Cookie) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	return req
}

func run(app *framework.App, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "ordin_session" && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatal("no session cookie in response")
	return nil
}

// --- tests ---

func TestPasswordHashing(t *testing.T) {
	m := NewManager(newMemoryStore())
	hash, err := m.HashPassword("super-secret")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "super-secret") {
		t.Fatal("hash must not contain the plaintext password")
	}
	if !m.CheckPassword(hash, "super-secret") {
		t.Fatal("correct password must verify")
	}
	if m.CheckPassword(hash, "wrong") {
		t.Fatal("wrong password must not verify")
	}
}

func TestRegisterLoginMeLogout(t *testing.T) {
	store := newMemoryStore()
	app := testApp(store)
	app.Post("/register", RegisterHandler)
	app.Post("/login", LoginHandler)
	app.Post("/logout", LogoutHandler, Required())
	app.Get("/me", func(c *framework.Context) error {
		return c.OK(CurrentUser(c))
	}, Required())

	// Register.
	rec := doRequest(t, app, http.MethodPost, "/register",
		`{"email":"Alice@Test.com","username":"alice","password":"password123"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "password") && strings.Contains(rec.Body.String(), "password_hash") {
		t.Fatalf("password hash leaked: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "$2a$") {
		t.Fatalf("bcrypt hash leaked: %s", rec.Body.String())
	}

	// Duplicate email.
	rec = doRequest(t, app, http.MethodPost, "/register",
		`{"email":"alice@test.com","username":"alice2","password":"password123"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: expected 409, got %d", rec.Code)
	}

	// Login with wrong password.
	rec = doRequest(t, app, http.MethodPost, "/login",
		`{"email":"alice@test.com","password":"wrong-password"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login: expected 401, got %d", rec.Code)
	}

	// Login (email case-insensitive).
	rec = doRequest(t, app, http.MethodPost, "/login",
		`{"email":"ALICE@test.com","password":"password123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	cookie := sessionCookie(t, rec)
	if !cookie.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("session cookie must be SameSite=Lax")
	}

	// /me with session.
	rec = doRequest(t, app, http.MethodGet, "/me", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("me: expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"email":"alice@test.com"`) {
		t.Fatalf("unexpected me payload: %s", rec.Body.String())
	}

	// Token rotated: the response carries a NEW cookie. The old token remains
	// valid briefly so concurrent browser requests do not invalidate each other.
	rotated := sessionCookie(t, rec)
	if rotated.Value == cookie.Value {
		t.Fatal("session token must rotate on every authenticated request")
	}
	rec = doRequest(t, app, http.MethodGet, "/me", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("old token must remain valid during grace period, got %d", rec.Code)
	}

	// Logout invalidates the rotated session.
	rec = doRequest(t, app, http.MethodPost, "/logout", "", rotated)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout: expected 204, got %d", rec.Code)
	}
	rec = doRequest(t, app, http.MethodGet, "/me", "", rotated)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("after logout expected 401, got %d", rec.Code)
	}
}

func TestConcurrentRequestsSurviveTokenRotation(t *testing.T) {
	store := newMemoryStore()
	manager := NewManager(store, WithTokenGracePeriod(time.Minute))
	if _, err := manager.Register(context.Background(), "parallel@test.com", "parallel", "password123"); err != nil {
		t.Fatal(err)
	}
	app := framework.New(framework.WithService(ServiceKey, manager))
	app.Post("/login", LoginHandler)
	app.Get("/me", func(c *framework.Context) error { return c.OK(CurrentUser(c)) }, Required())

	login := doRequest(t, app, http.MethodPost, "/login", `{"email":"parallel@test.com","password":"password123"}`)
	cookie := sessionCookie(t, login)

	const requests = 8
	codes := make(chan int, requests)
	var wg sync.WaitGroup
	for range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doRequest(t, app, http.MethodGet, "/me", "", cookie)
			codes <- rec.Code
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != http.StatusOK {
			t.Fatalf("concurrent request failed during rotation: %d", code)
		}
	}
}

func TestRequiredReturnsInternalErrorOnStoreFailure(t *testing.T) {
	store := &failingSessionStore{memoryStore: newMemoryStore(), err: errors.New("database unavailable")}
	app := testApp(store)
	app.Get("/private", func(c *framework.Context) error {
		return c.OK("secret")
	}, Required())

	rec := doRequest(t, app, http.MethodGet, "/private", "", &http.Cookie{Name: "ordin_session", Value: "token"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("backend failure must be 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "database unavailable") {
		t.Fatalf("backend error leaked: %s", rec.Body.String())
	}
}

func TestRequiredRejectsAnonymous(t *testing.T) {
	app := testApp(newMemoryStore())
	app.Get("/private", func(c *framework.Context) error {
		return c.OK("secret")
	}, Required())

	rec := doRequest(t, app, http.MethodGet, "/private", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "error") {
		t.Fatalf("expected JSON error, got %q", rec.Body.String())
	}
}

func TestOptionalPassesAnonymousAndUser(t *testing.T) {
	store := newMemoryStore()
	app := testApp(store)
	app.Post("/login", LoginHandler)
	app.Get("/feed", func(c *framework.Context) error {
		if user := CurrentUser(c); user != nil {
			return c.Text(200, "hello "+user.Username)
		}
		return c.Text(200, "hello anonymous")
	}, Optional())

	rec := doRequest(t, app, http.MethodGet, "/feed", "")
	if rec.Body.String() != "hello anonymous" {
		t.Fatalf("anonymous: got %q", rec.Body.String())
	}

	if _, err := NewManager(store).Register(context.Background(), "bob@test.com", "bob", "password123"); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(t, app, http.MethodPost, "/login", `{"email":"bob@test.com","password":"password123"}`)
	cookie := sessionCookie(t, rec)

	rec = doRequest(t, app, http.MethodGet, "/feed", "", cookie)
	if rec.Body.String() != "hello bob" {
		t.Fatalf("authenticated: got %q", rec.Body.String())
	}
}

func TestSessionExpiry(t *testing.T) {
	store := newMemoryStore()
	manager := NewManager(store, WithSessionTTL(time.Hour))

	current := time.Now()
	manager.now = func() time.Time { return current }

	app := framework.New(framework.WithService(ServiceKey, manager))
	app.Post("/login", LoginHandler)
	app.Get("/me", func(c *framework.Context) error {
		return c.OK(CurrentUser(c))
	}, Required())

	if _, err := manager.Register(context.Background(), "carol@test.com", "carol", "password123"); err != nil {
		t.Fatal(err)
	}
	rec := doRequest(t, app, http.MethodPost, "/login", `{"email":"carol@test.com","password":"password123"}`)
	cookie := sessionCookie(t, rec)

	// Within TTL — works.
	rec = doRequest(t, app, http.MethodGet, "/me", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("within TTL: expected 200, got %d", rec.Code)
	}

	// After TTL — rejected. Note the rotation above moved expiry to
	// current+1h, so jump past that.
	current = current.Add(2 * time.Hour)
	rec = doRequest(t, app, http.MethodGet, "/me", "", sessionCookie(t, rec))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired session: expected 401, got %d", rec.Code)
	}
}

func TestTokenStoredAsHashOnly(t *testing.T) {
	store := newMemoryStore()
	manager := NewManager(store)
	user, err := manager.Register(context.Background(), "dave@test.com", "dave", "password123")
	if err != nil {
		t.Fatal(err)
	}

	app := framework.New(framework.WithService(ServiceKey, manager))
	app.Post("/login", LoginHandler)
	rec := doRequest(t, app, http.MethodPost, "/login", `{"email":"dave@test.com","password":"password123"}`)
	cookie := sessionCookie(t, rec)

	for _, session := range store.sessions {
		if session.TokenHash == cookie.Value {
			t.Fatal("store must never contain the raw token")
		}
		if session.TokenHash != hashToken(cookie.Value) {
			t.Fatal("store must contain the SHA-256 hash of the token")
		}
	}
	_ = user
}

func TestUserJSONNeverContainsPassword(t *testing.T) {
	user := &User{ID: 1, Email: "e@test.com", Username: "e", PasswordHash: "$2a$10$abc"}
	app := framework.New()
	app.Get("/u", func(c *framework.Context) error { return c.OK(user) })
	rec := doRequest(t, app, http.MethodGet, "/u", "")
	if strings.Contains(rec.Body.String(), "2a$10") || strings.Contains(rec.Body.String(), "assword") {
		t.Fatalf("password hash leaked into JSON: %s", rec.Body.String())
	}
}

func TestInactiveUserRejected(t *testing.T) {
	store := newMemoryStore()
	manager := NewManager(store)
	app := framework.New(framework.WithService(ServiceKey, manager))
	app.Post("/login", LoginHandler)
	app.Get("/me", func(c *framework.Context) error { return c.OK(CurrentUser(c)) }, Required())

	user, err := manager.Register(context.Background(), "eve@test.com", "eve", "password123")
	if err != nil {
		t.Fatal(err)
	}
	rec := doRequest(t, app, http.MethodPost, "/login", `{"email":"eve@test.com","password":"password123"}`)
	cookie := sessionCookie(t, rec)

	// Deactivate the user; the existing session must stop working.
	store.mu.Lock()
	store.users[user.ID].IsActive = false
	store.mu.Unlock()

	rec = doRequest(t, app, http.MethodGet, "/me", "", cookie)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("inactive user: expected 401, got %d", rec.Code)
	}
}

func TestEmailTakenErrorMapping(t *testing.T) {
	store := newMemoryStore()
	manager := NewManager(store)
	if _, err := manager.Register(context.Background(), "f@test.com", "f", "password123"); err != nil {
		t.Fatal(err)
	}
	_, err := manager.Register(context.Background(), "F@test.com", "f2", "password123")
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("expected ErrEmailTaken, got %v", err)
	}
}
