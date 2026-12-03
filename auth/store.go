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
	RotateSessionToken(ctx context.Context, id int64, oldTokenHash, newTokenHash string, expiresAt time.Time, gracePeriod time.Duration) error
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
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO sessions (user_id, token_hash, expires_at, ip, user_agent)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id, created_at`,
		session.UserID, session.TokenHash, session.ExpiresAt, session.IP, session.UserAgent,
	).Scan(&session.ID, &session.CreatedAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO session_tokens (session_id, token_hash, expires_at) VALUES ($1, $2, $3)`,
		session.ID, session.TokenHash, session.ExpiresAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresStore) SessionByTokenHash(ctx context.Context, tokenHash string) (*Session, error) {
	var session Session
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT s.id, s.user_id, t.token_hash, s.expires_at, s.created_at, s.ip, s.user_agent
		 FROM session_tokens t
		 JOIN sessions s ON s.id = t.session_id
		 WHERE t.token_hash = $1 AND t.expires_at > now() AND s.expires_at > now()`, tokenHash,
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

func (s *PostgresStore) RotateSessionToken(ctx context.Context, id int64, oldTokenHash, newTokenHash string, expiresAt time.Time, gracePeriod time.Duration) error {
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx,
		`UPDATE session_tokens
		 SET expires_at = LEAST(expires_at, now() + ($1 * interval '1 millisecond'))
		 WHERE session_id = $2 AND token_hash = $3`,
		gracePeriod.Milliseconds(), id, oldTokenHash)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return err
	} else if affected == 0 {
		return ErrSessionNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO session_tokens (session_id, token_hash, expires_at) VALUES ($1, $2, $3)`,
		id, newTokenHash, expiresAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET token_hash = $1, expires_at = GREATEST(expires_at, $2) WHERE id = $3`,
		newTokenHash, expiresAt, id); err != nil {
		return err
	}
	return tx.Commit()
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
