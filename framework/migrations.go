package framework

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

const migrationAdvisoryLock int64 = 0x4f5244494e // "ORDIN"

type Migrator struct {
	db *DB
}

func NewMigrator(db *DB) *Migrator {
	return &Migrator{db: db}
}

// Run applies pending SQL migrations in lexical filename order. A PostgreSQL
// advisory lock prevents multiple application replicas from migrating at the
// same time. Each migration and its tracking row are committed atomically.
// Applied files are protected by a SHA-256 checksum.
func (m *Migrator) Run(ctx context.Context, dir string) error {
	if m == nil || m.db == nil || m.db.SQL() == nil {
		return errors.New("migrator database is not configured")
	}

	lockConn, err := m.db.SQL().Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer lockConn.Close()
	if _, err := lockConn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrationAdvisoryLock); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		_, _ = lockConn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, migrationAdvisoryLock)
	}()

	if _, err := m.db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS migrations (
			name TEXT PRIMARY KEY,
			checksum TEXT,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		ALTER TABLE migrations ADD COLUMN IF NOT EXISTS checksum TEXT
	`); err != nil {
		return fmt.Errorf("prepare migrations table: %w", err)
	}

	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return err
	}
	sort.Strings(files)

	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", filepath.Base(file), err)
		}
		name := filepath.Base(file)
		checksum := migrationChecksum(content)

		var stored sql.NullString
		err = m.db.SQL().QueryRowContext(ctx, `SELECT checksum FROM migrations WHERE name = $1`, name).Scan(&stored)
		switch {
		case err == nil:
			if stored.Valid && stored.String != "" && stored.String != checksum {
				return fmt.Errorf("migration %s checksum changed: stored=%s current=%s", name, stored.String, checksum)
			}
			// Upgrade tracking rows created by older ORDIN versions.
			if !stored.Valid || stored.String == "" {
				if _, err := m.db.Exec(ctx, `UPDATE migrations SET checksum = $1 WHERE name = $2`, checksum, name); err != nil {
					return fmt.Errorf("store migration %s checksum: %w", name, err)
				}
			}
			continue
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("check migration %s: %w", name, err)
		}

		if err := m.apply(ctx, file, name, checksum, content); err != nil {
			return fmt.Errorf("migration %s failed: %w", name, err)
		}
	}

	return nil
}

func migrationChecksum(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func (m *Migrator) apply(ctx context.Context, file, name, checksum string, content []byte) error {
	// PostgreSQL dumps with COPY ... FROM stdin need COPY protocol, not plain Exec.
	if bytes.Contains(bytes.ToUpper(content), []byte("FROM STDIN")) {
		return m.runPostgresDump(ctx, file, name, checksum)
	}

	tx, err := m.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if strings.TrimSpace(string(content)) != "" {
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migrations(name, checksum) VALUES($1, $2)`, name, checksum); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Migrator) runPostgresDump(ctx context.Context, file, name, checksum string) error {
	conn, err := pgx.Connect(ctx, m.db.DSN())
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 1024*1024)
	var stmt strings.Builder

	for {
		line, readErr := r.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "--") || trimmed == "" {
				// Keep comments harmless and avoid executing comment-only statements.
				if readErr == nil {
					continue
				}
			} else {
				stmt.WriteString(line)
				if isCopyFromStdin(stmt.String()) {
					copySQL := strings.TrimSpace(stmt.String())
					stmt.Reset()

					data, err := readCopyData(r)
					if err != nil {
						return err
					}
					if _, err := tx.Conn().PgConn().CopyFrom(ctx, bytes.NewReader(data), copySQL); err != nil {
						return err
					}
				} else if statementLooksComplete(stmt.String()) {
					query := strings.TrimSpace(stmt.String())
					stmt.Reset()
					if query != "" {
						if _, err := tx.Exec(ctx, query); err != nil {
							return err
						}
					}
				}
			}
		}

		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}

	if query := strings.TrimSpace(stmt.String()); query != "" {
		if _, err := tx.Exec(ctx, query); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO migrations(name, checksum) VALUES($1, $2)`, name, checksum); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func isCopyFromStdin(query string) bool {
	s := strings.ToUpper(strings.TrimSpace(query))
	return strings.HasPrefix(s, "COPY ") && strings.Contains(s, " FROM STDIN") && strings.HasSuffix(s, ";")
}

func readCopyData(r *bufio.Reader) ([]byte, error) {
	var b bytes.Buffer
	for {
		line, err := r.ReadString('\n')
		if len(line) > 0 {
			if strings.TrimRight(line, "\r\n") == `\.` {
				return b.Bytes(), nil
			}
			b.WriteString(line)
		}
		if err == io.EOF {
			return nil, fmt.Errorf("unexpected EOF while reading COPY data")
		}
		if err != nil {
			return nil, err
		}
	}
}

func statementLooksComplete(query string) bool {
	s := strings.TrimSpace(query)
	if s == "" || !strings.HasSuffix(s, ";") {
		return false
	}
	return !insideSingleQuote(s) && !insideDollarQuote(s)
}

func insideSingleQuote(s string) bool {
	in := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			in = !in
		}
	}
	return in
}

func insideDollarQuote(s string) bool {
	var tag string
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		j := i + 1
		for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
			j++
		}
		if j < len(s) && s[j] == '$' {
			candidate := s[i : j+1]
			if tag == "" {
				tag = candidate
			} else if tag == candidate {
				tag = ""
			}
			i = j
		}
	}
	return tag != ""
}
