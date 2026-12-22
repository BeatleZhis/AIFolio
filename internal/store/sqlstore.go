package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// ErrNotApplied is returned by compare-and-set statements that matched no row.
var ErrNotApplied = errors.New("row not applied")

// MetaConfig selects and configures the metadata engine.
type MetaConfig struct {
	Driver      string // "sqlite" or "postgres"
	SQLitePath  string
	PostgresDSN string
}

type sqlStore struct {
	db      *sql.DB
	dialect string
}

// Open connects to the metadata database and applies migrations.
func Open(ctx context.Context, cfg MetaConfig) (Store, error) {
	s := &sqlStore{}
	switch cfg.Driver {
	case "", "sqlite":
		s.dialect = "sqlite"
		if err := os.MkdirAll(filepath.Dir(cfg.SQLitePath), 0o750); err != nil {
			return nil, err
		}
		dsn := "file:" + cfg.SQLitePath +
			"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)" +
			"&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			return nil, err
		}
		// One connection: every transaction takes the write lock up front, so
		// callers queue on the pool instead of racing into SQLITE_BUSY.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		s.db = db
	case "postgres":
		s.dialect = "postgres"
		db, err := sql.Open("pgx", cfg.PostgresDSN)
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(16)
		db.SetMaxIdleConns(4)
		db.SetConnMaxLifetime(30 * time.Minute)
		s.db = db
	default:
		return nil, fmt.Errorf("unknown metadata driver %q", cfg.Driver)
	}
	if err := s.Ping(ctx); err != nil {
		s.Close()
		return nil, fmt.Errorf("metadata database: %w", err)
	}
	return s, nil
}

func (s *sqlStore) Dialect() string { return s.dialect }

func (s *sqlStore) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *sqlStore) Close() error { return s.db.Close() }

// lockKey serializes transactions on Postgres, mirroring SQLite's single
// writer: the same guarantee on both engines.
const lockKey = 717827240

func (s *sqlStore) InTx(ctx context.Context, fn func(context.Context, *Q) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if s.dialect == "postgres" {
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock("+strconv.Itoa(lockKey)+")"); err != nil {
			return err
		}
	}
	if err := fn(ctx, &Q{tx: tx, d: s.dialect}); err != nil {
		return err
	}
	return tx.Commit()
}

func blobType(d string) string {
	if d == "postgres" {
		return "BYTEA"
	}
	return "BLOB"
}

var schema = `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	email TEXT NOT NULL UNIQUE,
	display_name TEXT NOT NULL DEFAULT '',
	roles TEXT NOT NULL DEFAULT '[]',
	bytes_used BIGINT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS identities (
	issuer TEXT NOT NULL,
	subject TEXT NOT NULL,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (issuer, subject)
);
CREATE TABLE IF NOT EXISTS connections (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	token_hash TEXT UNIQUE,
	client_id TEXT,
	created_at BIGINT NOT NULL,
	expires_at BIGINT,
	revoked_at BIGINT,
	last_used_at BIGINT
);
CREATE INDEX IF NOT EXISTS idx_connections_user ON connections(user_id, created_at);
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL UNIQUE,
	created_at BIGINT NOT NULL,
	expires_at BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS artifacts (
	id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL REFERENCES users(id),
	connection_id TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	format TEXT NOT NULL,
	visibility TEXT NOT NULL DEFAULT 'link',
	version BIGINT NOT NULL DEFAULT 1,
	desired_build TEXT,
	published_build TEXT,
	published_byte_size BIGINT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	first_published_at BIGINT,
	deleted_at BIGINT
);
CREATE INDEX IF NOT EXISTS idx_artifacts_owner ON artifacts(owner_id, updated_at);
CREATE TABLE IF NOT EXISTS builds (
	id TEXT PRIMARY KEY,
	artifact_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
	status TEXT NOT NULL,
	source_key TEXT,
	source_inline {{BLOB}},
	source_size BIGINT NOT NULL DEFAULT 0,
	html_key TEXT,
	html_inline {{BLOB}},
	html_size BIGINT NOT NULL DEFAULT 0,
	sha256 TEXT NOT NULL,
	idempotency TEXT NOT NULL UNIQUE,
	request_hash TEXT NOT NULL,
	error TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL,
	started_at BIGINT,
	finished_at BIGINT
);
CREATE INDEX IF NOT EXISTS idx_builds_artifact ON builds(artifact_id, created_at);
CREATE INDEX IF NOT EXISTS idx_builds_queue ON builds(status, created_at);
CREATE TABLE IF NOT EXISTS heartbeats (
	name TEXT PRIMARY KEY,
	ts BIGINT NOT NULL
);
`
var migrations = []struct {
	version int
	stmts   []string
}{
	{1, splitStmts(schema)},
	// The built-in password login keeps its hashes in a table of their own:
	// no query that lists or loads users ever touches them.
	{2, splitStmts(`
CREATE TABLE IF NOT EXISTS user_passwords (
	user_id TEXT NOT NULL PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	hash TEXT NOT NULL,
	failed_attempts INTEGER NOT NULL DEFAULT 0,
	locked_until BIGINT NOT NULL DEFAULT 0,
	updated_at BIGINT NOT NULL
);
`)},
	// The rate limiter's counters. Added after the first installs: an existing
	// database gets it from here, never from the first migration — a table put
	// into `schema` is created only where the database was born after it (one
	// deployment counted nothing and logged "no such table").
	{3, splitStmts(`
CREATE TABLE IF NOT EXISTS rate_limits (
	scope TEXT NOT NULL,
	client TEXT NOT NULL,
	window_start BIGINT NOT NULL,
	count INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (scope, client)
);
`)},
	// The audit log: one row per state change, written in the transaction that
	// made the change. Like rate_limits it lives here, not in `schema`, so an
	// installed database receives it from the migration.
	{4, splitStmts(`
CREATE TABLE IF NOT EXISTS audit_log (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	connection_id TEXT NOT NULL DEFAULT '',
	via TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL,
	target_id TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_account ON audit_log(account_id, at);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_log(at);
`)},
}

func splitStmts(raw string) []string {
	var out []string
	for _, s := range strings.Split(raw, ";\n") {
		if strings.TrimSpace(s) != "" {
			out = append(out, s+";")
		}
	}
	return out
}

func (s *sqlStore) Migrate(ctx context.Context) error {
	return s.InTx(ctx, func(ctx context.Context, q *Q) error {
		if _, err := q.exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at BIGINT NOT NULL)"); err != nil {
			return err
		}
		var current sql.NullInt64
		if err := q.row(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&current); err != nil {
			return err
		}
		for _, m := range migrations {
			if m.version <= int(current.Int64) {
				continue
			}
			for _, stmt := range m.stmts {
				if _, err := q.exec(ctx, strings.ReplaceAll(stmt, "{{BLOB}}", blobType(s.dialect))); err != nil {
					return fmt.Errorf("migration %d: %w", m.version, err)
				}
			}
			if _, err := q.exec(ctx, "INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)", m.version, time.Now().UnixMicro()); err != nil {
				return err
			}
		}
		return nil
	})
}

// rebind converts "?" placeholders to Postgres "$n" form.
func rebind(d, query string) string {
	if d != "postgres" {
		return query
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func at(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMicro()
}

func tp(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.UnixMicro(n.Int64).UTC()
	return &t
}

func sp(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}
