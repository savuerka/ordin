// Package auth provides session-based authentication for ORDIN applications:
// bcrypt password hashing, database-backed sessions with token rotation,
// registration/login/logout handlers and Required/Optional middleware.
//
// Typical usage:
//
//	app := ordin.New(ordin.Dev(), ordin.WithAuth(db))
//
//	app.Post("/register", auth.RegisterHandler)
//	app.Post("/login", auth.LoginHandler)
//	app.Post("/logout", auth.LogoutHandler, auth.Required())
//
//	api := app.Route("/api", auth.Required())
//	api.Get("/me", func(c *ordin.Context) error {
//	    return c.OK(auth.CurrentUser(c))
//	})
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/savuerka/ordin/framework"
	"golang.org/x/crypto/bcrypt"
)

// ServiceKey is the framework service key under which the auth manager is
// registered by ordin.WithAuth.
const ServiceKey = "ordin.auth"

const userContextKey = "ordin.auth.user"

// Sentinel errors returned by Store implementations and the Manager.
var (
	ErrUserNotFound    = errors.New("auth: user not found")
	ErrSessionNotFound = errors.New("auth: session not found")
	ErrEmailTaken      = errors.New("auth: email is already registered")
	ErrInvalidCreds    = errors.New("auth: invalid email or password")
	ErrInvalidEmail    = errors.New("auth: invalid email")
	ErrWeakPassword    = errors.New("auth: password must be at least 8 characters")
)

// User is an authenticated account. PasswordHash is never serialized to JSON.
type User struct {
	ID           int64     `json:"id" db:"id"`
	Email        string    `json:"email" db:"email"`
	Username     string    `json:"username" db:"username"`
	PasswordHash string    `json:"-" db:"password_hash"`
	IsActive     bool      `json:"is_active" db:"is_active"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
}

// Session is a single authenticated browser session. Only the SHA-256 hash of
// the bearer token is persisted, never the token itself.
type Session struct {
	ID        int64     `json:"id" db:"id"`
	UserID    int64     `json:"user_id" db:"user_id"`
	TokenHash string    `json:"-" db:"token_hash"`
	ExpiresAt time.Time `json:"expires_at" db:"expires_at"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	IP        string    `json:"ip" db:"ip"`
	UserAgent string    `json:"user_agent" db:"user_agent"`
}

// Config tunes the auth manager.
type Config struct {
	// CookieName is the session cookie name. Default "ordin_session".
	CookieName string
	// SessionTTL is the sliding session lifetime. Default 30 days.
	SessionTTL time.Duration
	// SecureCookie marks the cookie Secure (HTTPS only). Default false;
	// enable in production.
	SecureCookie bool
	// BcryptCost is the bcrypt work factor. Default bcrypt.DefaultCost.
	BcryptCost int
	// TrustProxyHeaders allows X-Forwarded-For to be used for session audit
	// metadata. Enable only behind a trusted proxy that overwrites the header.
	TrustProxyHeaders bool
	// TokenGracePeriod keeps a rotated token valid briefly so concurrent browser
	// requests do not invalidate each other. Default 30 seconds.
	TokenGracePeriod time.Duration
}

// Option updates Config.
type Option func(*Config)

// WithCookieName sets the session cookie name.
func WithCookieName(name string) Option {
	return func(c *Config) { c.CookieName = name }
}

// WithSessionTTL sets the sliding session lifetime.
func WithSessionTTL(ttl time.Duration) Option {
	return func(c *Config) { c.SessionTTL = ttl }
}

// WithSecureCookie marks the session cookie Secure (use behind HTTPS).
func WithSecureCookie() Option {
	return func(c *Config) { c.SecureCookie = true }
}

// WithBcryptCost sets the bcrypt cost.
func WithBcryptCost(cost int) Option {
	return func(c *Config) { c.BcryptCost = cost }
}

// WithTrustedProxyHeaders permits X-Forwarded-For for session IP metadata.
func WithTrustedProxyHeaders() Option {
	return func(c *Config) { c.TrustProxyHeaders = true }
}

// WithTokenGracePeriod configures how long a rotated token remains valid for
// concurrent in-flight requests. Values below zero are treated as zero.
func WithTokenGracePeriod(period time.Duration) Option {
	return func(c *Config) { c.TokenGracePeriod = period }
}

// Manager implements the authentication logic on top of a Store.
type Manager struct {
	store Store
	cfg   Config
	now   func() time.Time // overridable in tests
}

// NewManager creates a Manager on top of a Store.
func NewManager(store Store, options ...Option) *Manager {
	cfg := Config{
		CookieName:       "ordin_session",
		SessionTTL:       30 * 24 * time.Hour,
		BcryptCost:       bcrypt.DefaultCost,
		TokenGracePeriod: 30 * time.Second,
	}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	return &Manager{store: store, cfg: cfg, now: time.Now}
}

// NewPostgresManager creates a Manager backed by a PostgresStore.
func NewPostgresManager(db *framework.DB, options ...Option) *Manager {
	return NewManager(NewPostgresStore(db), options...)
}

// Store returns the underlying store.
func (m *Manager) Store() Store {
	return m.store
}

// HashPassword hashes a plaintext password with bcrypt.
func (m *Manager) HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), m.cfg.BcryptCost)
	return string(hash), err
}

// CheckPassword verifies a plaintext password against a bcrypt hash.
func (m *Manager) CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// Register creates a new active user. Returns ErrEmailTaken on duplicate email.
func (m *Manager) Register(ctx context.Context, email, username, password string) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	username = strings.TrimSpace(username)
	if !validEmail(email) {
		return nil, ErrInvalidEmail
	}
	if len(password) < 8 {
		return nil, ErrWeakPassword
	}

	hash, err := m.HashPassword(password)
	if err != nil {
		return nil, err
	}
	user := &User{Email: email, Username: username, PasswordHash: hash, IsActive: true}
	if err := m.store.CreateUser(ctx, user); err != nil {
		return nil, err
	}
	user.PasswordHash = ""
	return user, nil
}

// Login verifies credentials and starts a session, writing the session cookie.
func (m *Manager) Login(ctx *framework.Context, email, password string) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	user, err := m.store.UserByEmail(ctx.Ctx(), email)
	if errors.Is(err, ErrUserNotFound) {
		// Compare against a dummy hash so the response time does not reveal
		// whether the account exists.
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return nil, ErrInvalidCreds
	}
	if err != nil {
		return nil, err
	}
	if !user.IsActive || !m.CheckPassword(user.PasswordHash, password) {
		return nil, ErrInvalidCreds
	}

	if _, err := m.startSession(ctx, user.ID); err != nil {
		return nil, err
	}
	user.PasswordHash = ""
	return user, nil
}

// Logout invalidates the current session and clears the cookie.
func (m *Manager) Logout(ctx *framework.Context) error {
	cookie, err := ctx.Request.Cookie(m.cfg.CookieName)
	if errors.Is(err, http.ErrNoCookie) || cookie == nil || cookie.Value == "" {
		return nil
	}
	if err != nil {
		return err
	}
	session, err := m.store.SessionByTokenHash(ctx.Ctx(), hashToken(cookie.Value))
	if errors.Is(err, ErrSessionNotFound) {
		m.clearCookie(ctx)
		return nil
	}
	if err != nil {
		return fmt.Errorf("load auth session for logout: %w", err)
	}
	if err := m.store.DeleteSession(ctx.Ctx(), session.ID); err != nil {
		return fmt.Errorf("delete auth session: %w", err)
	}
	m.clearCookie(ctx)
	return nil
}

// Authenticate resolves the session cookie to a user. It is retained for
// backward compatibility and treats backend failures as anonymous requests.
// New middleware and applications should use AuthenticateE so database errors
// are not confused with invalid credentials.
func (m *Manager) Authenticate(ctx *framework.Context) *User {
	user, _ := m.AuthenticateE(ctx)
	return user
}

// AuthenticateE resolves the session cookie to a user and distinguishes an
// anonymous/invalid session (nil, nil) from a backend failure (nil, err).
func (m *Manager) AuthenticateE(ctx *framework.Context) (*User, error) {
	cookie, err := ctx.Request.Cookie(m.cfg.CookieName)
	if errors.Is(err, http.ErrNoCookie) || cookie == nil || cookie.Value == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	session, err := m.store.SessionByTokenHash(ctx.Ctx(), hashToken(cookie.Value))
	if errors.Is(err, ErrSessionNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load auth session: %w", err)
	}
	now := m.now()
	if now.After(session.ExpiresAt) {
		if err := m.store.DeleteSession(ctx.Ctx(), session.ID); err != nil {
			return nil, fmt.Errorf("delete expired auth session: %w", err)
		}
		m.clearCookie(ctx)
		return nil, nil
	}

	user, err := m.store.UserByID(ctx.Ctx(), session.UserID)
	if errors.Is(err, ErrUserNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load authenticated user: %w", err)
	}
	if !user.IsActive {
		return nil, nil
	}

	// Rotate the token on every authenticated request (Laravel-style).
	if _, err := m.rotateSession(ctx, session); err != nil {
		return nil, fmt.Errorf("rotate auth session: %w", err)
	}

	user.PasswordHash = ""
	return user, nil
}

func (m *Manager) startSession(ctx *framework.Context, userID int64) (*Session, error) {
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	now := m.now()
	session := &Session{
		UserID:    userID,
		TokenHash: hashToken(token),
		ExpiresAt: now.Add(m.cfg.SessionTTL),
		IP:        clientIP(ctx, m.cfg.TrustProxyHeaders),
		UserAgent: ctx.Request.UserAgent(),
	}
	if err := m.store.CreateSession(ctx.Ctx(), session); err != nil {
		return nil, err
	}
	m.setCookie(ctx, token, session.ExpiresAt)
	return session, nil
}

func (m *Manager) rotateSession(ctx *framework.Context, session *Session) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	expiresAt := m.now().Add(m.cfg.SessionTTL)
	grace := m.cfg.TokenGracePeriod
	if grace < 0 {
		grace = 0
	}
	if err := m.store.RotateSessionToken(ctx.Ctx(), session.ID, session.TokenHash, hashToken(token), expiresAt, grace); err != nil {
		return "", err
	}
	m.setCookie(ctx, token, expiresAt)
	return token, nil
}

func (m *Manager) setCookie(ctx *framework.Context, token string, expiresAt time.Time) {
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     m.cfg.CookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   m.cfg.SecureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) clearCookie(ctx *framework.Context) {
	http.SetCookie(ctx.Writer, &http.Cookie{
		Name:     m.cfg.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   m.cfg.SecureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}

// ManagerFrom resolves the auth manager registered via ordin.WithAuth.
func ManagerFrom(c *framework.Context) *Manager {
	manager, _ := c.Service(ServiceKey).(*Manager)
	return manager
}

// CurrentUser returns the authenticated user placed into the context by
// Required or Optional middleware, or nil for anonymous requests.
func CurrentUser(c *framework.Context) *User {
	user, _ := c.Value(userContextKey).(*User)
	return user
}

// Required is a middleware that rejects anonymous requests with 401 JSON,
// rotates the session token and places the user into the context.
func Required() framework.Middleware {
	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			manager := ManagerFrom(c)
			if manager == nil {
				return c.Error(framework.Internal(errors.New("auth is not configured")))
			}
			user, err := manager.AuthenticateE(c)
			if err != nil {
				return err
			}
			if user == nil {
				return c.Unauthorized("authentication required")
			}
			c.Set(userContextKey, user)
			return next(c)
		}
	}
}

// Optional is a middleware that lets anonymous requests through but places the
// user into the context when a valid session cookie is present.
func Optional() framework.Middleware {
	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			if manager := ManagerFrom(c); manager != nil {
				user, err := manager.AuthenticateE(c)
				if err != nil {
					return err
				}
				if user != nil {
					c.Set(userContextKey, user)
				}
			}
			return next(c)
		}
	}
}

// RegisterHandler handles POST /register with a JSON body
// {"email": "...", "username": "...", "password": "..."}.
func RegisterHandler(c *framework.Context) error {
	manager := ManagerFrom(c)
	if manager == nil {
		return c.Error(framework.Internal(errors.New("auth is not configured")))
	}

	var body struct {
		Email    string `json:"email"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.BindJSON(&body); err != nil {
		return c.BadRequest("invalid JSON body")
	}

	user, err := manager.Register(c.Ctx(), body.Email, body.Username, body.Password)
	switch {
	case errors.Is(err, ErrEmailTaken):
		return c.Conflict("email is already registered")
	case errors.Is(err, ErrInvalidEmail):
		return c.BadRequest(framework.Public("invalid email", framework.CodeUnprocessableEntity).With("field", "email"))
	case errors.Is(err, ErrWeakPassword):
		return c.BadRequest(framework.Public("password must be at least 8 characters", framework.CodeUnprocessableEntity).With("field", "password"))
	case err != nil:
		return err // internal: generic 500 to the client, cause in the log
	}
	return c.JSON(http.StatusCreated, user)
}

// LoginHandler handles POST /login with a JSON body
// {"email": "...", "password": "..."} and sets the session cookie.
func LoginHandler(c *framework.Context) error {
	manager := ManagerFrom(c)
	if manager == nil {
		return c.Error(framework.Internal(errors.New("auth is not configured")))
	}

	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.BindJSON(&body); err != nil {
		return c.BadRequest("invalid JSON body")
	}

	user, err := manager.Login(c, body.Email, body.Password)
	if errors.Is(err, ErrInvalidCreds) {
		return c.Unauthorized("invalid email or password")
	}
	if err != nil {
		return err
	}
	return c.OK(user)
}

// LogoutHandler invalidates the current session. Combine with Required():
//
//	app.Post("/logout", auth.LogoutHandler, auth.Required())
func LogoutHandler(c *framework.Context) error {
	manager := ManagerFrom(c)
	if manager == nil {
		return c.Error(framework.Internal(errors.New("auth is not configured")))
	}
	if err := manager.Logout(c); err != nil {
		return err
	}
	return c.NoContent()
}

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("ordin-dummy-password"), bcrypt.MinCost)

func newToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func validEmail(email string) bool {
	at := strings.Index(email, "@")
	return at > 0 && at < len(email)-1 && strings.Contains(email[at:], ".")
}

func clientIP(c *framework.Context, trustProxyHeaders bool) string {
	if trustProxyHeaders {
		if forwarded := c.Request.Header.Get("X-Forwarded-For"); forwarded != "" {
			first, _, _ := strings.Cut(forwarded, ",")
			if first = strings.TrimSpace(first); first != "" {
				return first
			}
		}
	}
	if host, _, err := net.SplitHostPort(c.Request.RemoteAddr); err == nil {
		return host
	}
	return c.Request.RemoteAddr
}
