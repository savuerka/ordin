package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/savuerka/ordin/framework"
)

// Store is the persistence backend for users and sessions.
// PostgresStore is the default implementation; tests and exotic setups can
// provide their own.
type Store interface {
	CreateUser(ctx context.Context, user *User) error
	UserByEmail(ctx context.Context, email string) (*User, error)
	UserByID(ctx context.Context, id int64) (*User, error)
	CreateSession(ctx context.Context, session *Session) error
	SessionByTokenHash(ctx context.Context, tokenHash string) (*Session, error)
	UpdateSessionToken(ctx context.Context, id int64, tokenHash string, expiresAt time.Time) error
	DeleteSession(ctx context.Context, id int64) error
	// DeleteExpiredSessions removes stale sessions; call it from a scheduler.
	DeleteExpiredSessions(ctx context.Context, now time.Time) error
}

// PostgresStore is a Store backed by PostgreSQL via the ORDIN DB handle.
type PostgresStore struct {
	db *framework.DB
}

// NewPostgresStore creates a Postgres-backed auth store.
func NewPostgresStore(db *framework.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

func (s *PostgresStore) CreateUser(ctx context.Context, user *User) error {
	err := s.db.SQL().QueryRowContext(ctx,
		`INSERT INTO users (email, username, password_hash, is_active)
		 VALUES ($1, $2, $3, $4)
		 RETURNING id, created_at`,
		user.Email, user.Username, user.PasswordHash, user.IsActive,
	).Scan(&user.ID, &user.CreatedAt)
	if isUniqueViolation(err) {
		return ErrEmailTaken
	}
	return err
}

func (s *PostgresStore) UserByEmail(ctx context.Context, email string) (*User, error) {
	return s.scanUser(ctx,
		`SELECT id, email, username, password_hash, is_active, created_at FROM users WHERE email = $1`, email)
}

func (s *PostgresStore) UserByID(ctx context.Context, id int64) (*User, error) {
	return s.scanUser(ctx,
		`SELECT id, email, username, password_hash, is_active, created_at FROM users WHERE id = $1`, id)
}

func (s *PostgresStore) scanUser(ctx context.Context, query string, arg any) (*User, error) {
	var user User
	err := s.db.SQL().QueryRowContext(ctx, query, arg).Scan(
		&user.ID, &user.Email, &user.Username, &user.PasswordHash, &user.IsActive, &user.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *PostgresStore) CreateSession(ctx context.Context, session *Session) error {
	return s.db.SQL().QueryRowContext(ctx,
		`INSERT INTO sessions (user_id, token_hash, expires_at, ip, user_agent)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id, created_at`,
		session.UserID, session.TokenHash, session.ExpiresAt, session.IP, session.UserAgent,
	).Scan(&session.ID, &session.CreatedAt)
}

func (s *PostgresStore) SessionByTokenHash(ctx context.Context, tokenHash string) (*Session, error) {
	var session Session
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT id, user_id, token_hash, expires_at, created_at, ip, user_agent
		 FROM sessions WHERE token_hash = $1`, tokenHash,
	).Scan(&session.ID, &session.UserID, &session.TokenHash, &session.ExpiresAt,
		&session.CreatedAt, &session.IP, &session.UserAgent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func (s *PostgresStore) UpdateSessionToken(ctx context.Context, id int64, tokenHash string, expiresAt time.Time) error {
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE sessions SET token_hash = $1, expires_at = $2 WHERE id = $3`,
		tokenHash, expiresAt, id)
	return err
}

func (s *PostgresStore) DeleteSession(ctx context.Context, id int64) error {
	_, err := s.db.SQL().ExecContext(ctx, `DELETE FROM sessions WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	_, err := s.db.SQL().ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < $1`, now)
	return err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
