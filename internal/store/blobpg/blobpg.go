// Package blobpg keeps artifact bodies in a Postgres table for the "everything
// in Postgres" deployment and implements store.BlobStore.
package blobpg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/BeatleZhis/AIFolio/internal/store"
)

// lockKey serializes schema creation across processes. It sits next to the
// metadata store's advisory lock on purpose: a different number means the two
// never block each other.
const lockKey = 717827241

// created_at is unix microseconds, like every timestamp in the metadata store.
const schema = `CREATE TABLE IF NOT EXISTS blobs (
	key TEXT PRIMARY KEY,
	data BYTEA NOT NULL,
	size BIGINT NOT NULL,
	created_at BIGINT NOT NULL
)`

// ErrInvalidKey rejects a key outside the space every blob driver accepts.
var ErrInvalidKey = errors.New("invalid blob key")

// errNilBody guards against a nil reader, which would otherwise panic.
var errNilBody = errors.New("nil blob body")

// Store is a store.BlobStore backed by the blobs table. It owns its connection
// pool and never shares a transaction with the metadata store. It is safe for
// concurrent use.
type Store struct {
	db *sql.DB
}

var _ store.BlobStore = (*Store)(nil)

// Open connects to dsn and creates the blobs table if needed.
func Open(ctx context.Context, dsn string) (*Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("blobpg: postgres DSN is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("blobpg: open postgres: %w", err)
	}
	// Bodies move far more bytes than metadata rows; a small pool of their own
	// keeps blob traffic from crowding out (or joining) metadata transactions.
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("blobpg: migrate: %w", err)
	}
	return s, nil
}

// migrate creates the table. The transaction-level advisory lock keeps
// concurrent Open calls (several workers starting together) from racing on
// CREATE TABLE IF NOT EXISTS.
func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock("+strconv.Itoa(lockKey)+")"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}

// validateKey applies the same rules as the disk store so that every driver
// accepts the same key space: non-empty, no NUL or backslash, and no empty,
// "." or ".." segment.
func validateKey(key string) error {
	if key == "" || strings.ContainsAny(key, "\x00\\") {
		return ErrInvalidKey
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." {
			return ErrInvalidKey
		}
	}
	return nil
}

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Put stores the body under key and returns the number of bytes read. Keys are
// immutable: when the key already exists the existing row is kept, exactly as
// the disk store keeps the first file written.
func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if err := validateKey(key); err != nil {
		return 0, err
	}
	if r == nil {
		return 0, errNilBody
	}
	// A failed read stores nothing: Postgres gets the whole body or no row.
	data, err := io.ReadAll(r)
	if err != nil {
		return 0, fmt.Errorf("blobpg: read body: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO blobs (key, data, size, created_at) VALUES ($1, $2, $3, $4) ON CONFLICT (key) DO NOTHING",
		key, data, int64(len(data)), time.Now().UnixMicro(),
	); err != nil {
		return 0, fmt.Errorf("blobpg: put blob: %w", err)
	}
	return int64(len(data)), nil
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if err := validateKey(key); err != nil {
		return nil, err
	}
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT data FROM blobs WHERE key = $1", key).Scan(&data)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, store.ErrBlobNotFound
	case err != nil:
		return nil, fmt.Errorf("blobpg: get blob: %w", err)
	}
	return data, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	// Deleting a key that is not there is not an error: rows affected is ignored.
	if _, err := s.db.ExecContext(ctx, "DELETE FROM blobs WHERE key = $1", key); err != nil {
		return fmt.Errorf("blobpg: delete blob: %w", err)
	}
	return nil
}

// validatePrefix accepts everything validateKey does plus the empty prefix
// (list all) and one trailing slash.
func validatePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	return validateKey(strings.TrimSuffix(prefix, "/"))
}

// List returns every blob whose key starts with prefix, in key order. An empty
// prefix lists everything; one trailing slash is tolerated.
func (s *Store) List(ctx context.Context, prefix string) ([]store.BlobInfo, error) {
	if err := validatePrefix(prefix); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT key, size, created_at FROM blobs WHERE starts_with(key, $1) ORDER BY key", prefix)
	if err != nil {
		return nil, fmt.Errorf("blobpg: list blobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.BlobInfo
	for rows.Next() {
		var (
			k       string
			size    int64
			created int64
		)
		if err := rows.Scan(&k, &size, &created); err != nil {
			return nil, fmt.Errorf("blobpg: list blobs: %w", err)
		}
		out = append(out, store.BlobInfo{Key: k, Size: size, ModTime: time.UnixMicro(created).UTC()})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("blobpg: list blobs: %w", err)
	}
	return out, nil
}

// Close releases the connection pool.
func (s *Store) Close() error { return s.db.Close() }
