package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

// Q carries every statement. It is only valid inside Store.InTx.
type Q struct {
	tx *sql.Tx
	d  string
}

type scanner interface{ Scan(dest ...any) error }

func (q *Q) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return q.tx.QueryContext(ctx, rebind(q.d, query), args...)
}

func (q *Q) row(ctx context.Context, query string, args ...any) *sql.Row {
	return q.tx.QueryRowContext(ctx, rebind(q.d, query), args...)
}

func (q *Q) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return q.tx.ExecContext(ctx, rebind(q.d, query), args...)
}

// apply runs a compare-and-set statement: exactly one row must change.
func (q *Q) apply(ctx context.Context, query string, args ...any) error {
	res, err := q.exec(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%w: %s", ErrNotApplied, statementName(query))
	}
	return nil
}

// statementName names a statement in errors without echoing its parameters.
func statementName(query string) string {
	name := query
	if i := strings.IndexByte(query, '('); i > 0 {
		name = query[:i]
	} else if i := strings.Index(query, " SET "); i > 0 {
		name = query[:i]
	}
	return strings.TrimSpace(name)
}

// maxZero clamps an expression at zero on both engines.
func (q *Q) maxZero(expr string) string {
	if q.d == "postgres" {
		return "GREATEST(0, " + expr + ")"
	}
	return "MAX(0, " + expr + ")"
}

func noRows(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NotFound(what)
	}
	return err
}

func nullable(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// ptr turns an empty key into a SQL NULL.
func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// nullBody maps an absent inline body to SQL NULL.
func nullBody(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// ---- users ----

const userCols = "id, email, display_name, roles, bytes_used, created_at"

func scanUser(sc scanner) (*domain.User, error) {
	var u domain.User
	var roles string
	var created int64
	if err := sc.Scan(&u.ID, &u.Email, &u.DisplayName, &roles, &u.BytesUsed, &created); err != nil {
		return nil, err
	}
	u.Roles = domain.UnmarshalRoles(roles)
	u.CreatedAt = time.UnixMicro(created).UTC()
	return &u, nil
}

func (q *Q) GetUser(ctx context.Context, id string) (*domain.User, error) {
	u, err := scanUser(q.row(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", id))
	if err != nil {
		return nil, noRows(err, "user")
	}
	return u, nil
}

func (q *Q) UserByEmail(ctx context.Context, email string) (*domain.User, error) {
	u, err := scanUser(q.row(ctx, "SELECT "+userCols+" FROM users WHERE email = ?", email))
	if err != nil {
		return nil, noRows(err, "user")
	}
	return u, nil
}

// UpsertUser creates the user or refreshes its display name; it returns the id.
func (q *Q) UpsertUser(ctx context.Context, u *domain.User) (string, error) {
	var id string
	err := q.row(ctx, "INSERT INTO users (id, email, display_name, roles, bytes_used, created_at) VALUES (?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT(email) DO UPDATE SET display_name = excluded.display_name RETURNING id",
		u.ID, u.Email, u.DisplayName, domain.MarshalRoles(u.Roles), u.BytesUsed, at(&u.CreatedAt)).Scan(&id)
	return id, err
}

// AddUserBytes charges delta against the user's quota; limit <= 0 means no limit.
func (q *Q) AddUserBytes(ctx context.Context, userID string, delta, limit int64) (bool, error) {
	if delta < 0 {
		_, err := q.exec(ctx, "UPDATE users SET bytes_used = "+q.maxZero("bytes_used - ?")+" WHERE id = ?", -delta, userID)
		return err == nil, err
	}
	if limit <= 0 {
		_, err := q.exec(ctx, "UPDATE users SET bytes_used = bytes_used + ? WHERE id = ?", delta, userID)
		return err == nil, err
	}
	res, err := q.exec(ctx, "UPDATE users SET bytes_used = bytes_used + ? WHERE id = ? AND bytes_used + ? <= ?", delta, userID, delta, limit)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (q *Q) Identity(ctx context.Context, issuer, subject string) (string, error) {
	var id string
	err := q.row(ctx, "SELECT user_id FROM identities WHERE issuer = ? AND subject = ?", issuer, subject).Scan(&id)
	if err != nil {
		return "", noRows(err, "identity")
	}
	return id, nil
}

// LinkIdentity binds an external identity to a user, re-binding on conflict.
func (q *Q) LinkIdentity(ctx context.Context, issuer, subject, userID string, now time.Time) error {
	_, err := q.exec(ctx, "INSERT INTO identities (issuer, subject, user_id, created_at) VALUES (?, ?, ?, ?) "+
		"ON CONFLICT(issuer, subject) DO UPDATE SET user_id = excluded.user_id", issuer, subject, userID, now.UnixMicro())
	return err
}

// ---- connections ----

const connCols = "id, user_id, kind, label, token_hash, client_id, created_at, expires_at, revoked_at, last_used_at"

func scanConn(sc scanner) (*domain.Connection, error) {
	var c domain.Connection
	var hash, client sql.NullString
	var created int64
	var exp, rev, used sql.NullInt64
	if err := sc.Scan(&c.ID, &c.UserID, &c.Kind, &c.Label, &hash, &client, &created, &exp, &rev, &used); err != nil {
		return nil, err
	}
	c.TokenHash, c.ClientID = sp(hash), sp(client)
	c.CreatedAt = time.UnixMicro(created).UTC()
	c.ExpiresAt, c.RevokedAt, c.LastUsedAt = tp(exp), tp(rev), tp(used)
	return &c, nil
}

func (q *Q) InsertConnection(ctx context.Context, c *domain.Connection) error {
	_, err := q.exec(ctx, "INSERT INTO connections ("+connCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		c.ID, c.UserID, c.Kind, c.Label, nullable(c.TokenHash), nullable(c.ClientID), at(&c.CreatedAt), at(c.ExpiresAt), at(c.RevokedAt), at(c.LastUsedAt))
	return err
}

func (q *Q) GetConnection(ctx context.Context, id string) (*domain.Connection, error) {
	c, err := scanConn(q.row(ctx, "SELECT "+connCols+" FROM connections WHERE id = ?", id))
	if err != nil {
		return nil, noRows(err, "connection")
	}
	return c, nil
}

// ConnectionByTokenHash resolves an active personal token.
func (q *Q) ConnectionByTokenHash(ctx context.Context, hash string, now time.Time) (*domain.Connection, error) {
	c, err := scanConn(q.row(ctx, "SELECT "+connCols+" FROM connections WHERE token_hash = ? AND revoked_at IS NULL "+
		"AND (expires_at IS NULL OR expires_at > ?)", hash, now.UnixMicro()))
	if err != nil {
		return nil, noRows(err, "connection")
	}
	return c, nil
}

// ConnectionByClient finds the live OAuth connection for a (user, client) pair.
func (q *Q) ConnectionByClient(ctx context.Context, userID, clientID string) (*domain.Connection, error) {
	c, err := scanConn(q.row(ctx, "SELECT "+connCols+" FROM connections WHERE user_id = ? AND kind = ? AND client_id = ? "+
		"AND revoked_at IS NULL", userID, domain.ConnectionOAuth, clientID))
	if err != nil {
		return nil, noRows(err, "connection")
	}
	return c, nil
}

// ConnectionByKind returns the user's live connection of a kind, if any.
func (q *Q) ConnectionByKind(ctx context.Context, userID string, kind domain.ConnectionKind) (*domain.Connection, error) {
	c, err := scanConn(q.row(ctx, "SELECT "+connCols+" FROM connections WHERE user_id = ? AND kind = ? AND revoked_at IS NULL "+
		"ORDER BY created_at LIMIT 1", userID, kind))
	if err != nil {
		return nil, noRows(err, "connection")
	}
	return c, nil
}

func (q *Q) ListConnections(ctx context.Context, userID string) ([]domain.Connection, error) {
	rows, err := q.query(ctx, "SELECT "+connCols+" FROM connections WHERE user_id = ? AND revoked_at IS NULL ORDER BY created_at", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Connection
	for rows.Next() {
		c, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (q *Q) RevokeConnection(ctx context.Context, id string, now time.Time) error {
	_, err := q.exec(ctx, "UPDATE connections SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", now.UnixMicro(), id)
	return err
}

func (q *Q) TouchConnection(ctx context.Context, id string, now time.Time) error {
	_, err := q.exec(ctx, "UPDATE connections SET last_used_at = ? WHERE id = ?", now.UnixMicro(), id)
	return err
}

// ---- sessions ----

func (q *Q) InsertSession(ctx context.Context, s *domain.Session) error {
	_, err := q.exec(ctx, "INSERT INTO sessions (id, user_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?, ?)",
		s.ID, s.UserID, s.TokenHash, at(&s.CreatedAt), at(&s.ExpiresAt))
	return err
}

func (q *Q) SessionByTokenHash(ctx context.Context, hash string, now time.Time) (*domain.Session, error) {
	var s domain.Session
	var created, exp int64
	err := q.row(ctx, "SELECT id, user_id, token_hash, created_at, expires_at FROM sessions WHERE token_hash = ? AND expires_at > ?",
		hash, now.UnixMicro()).Scan(&s.ID, &s.UserID, &s.TokenHash, &created, &exp)
	if err != nil {
		return nil, noRows(err, "session")
	}
	s.CreatedAt, s.ExpiresAt = time.UnixMicro(created).UTC(), time.UnixMicro(exp).UTC()
	return &s, nil
}

// SetUserPassword stores or replaces an account's password and lifts its lock.
func (q *Q) SetUserPassword(ctx context.Context, userID, hash string, now time.Time) error {
	_, err := q.exec(ctx, `INSERT INTO user_passwords (user_id, hash, failed_attempts, locked_until, updated_at) VALUES (?, ?, 0, 0, ?)
		ON CONFLICT(user_id) DO UPDATE SET hash = excluded.hash, failed_attempts = 0, locked_until = 0, updated_at = excluded.updated_at`,
		userID, hash, now.UnixMicro())
	return err
}

// UserPassword returns the stored hash and the lock state of an account's
// password; NotFound when the account has none.
func (q *Q) UserPassword(ctx context.Context, userID string) (hash string, failed int, lockedUntil time.Time, err error) {
	var locked int64
	err = q.row(ctx, "SELECT hash, failed_attempts, locked_until FROM user_passwords WHERE user_id = ?", userID).Scan(&hash, &failed, &locked)
	if err != nil {
		return "", 0, time.Time{}, noRows(err, "password")
	}
	if locked == 0 {
		// The zero time, not the epoch: "not locked" reads as IsZero.
		return hash, failed, time.Time{}, nil
	}
	return hash, failed, time.UnixMicro(locked).UTC(), nil
}

// UserPasswordFailed counts a failed attempt and locks the account once the
// count reaches max. It reports whether the account is locked now.
func (q *Q) UserPasswordFailed(ctx context.Context, userID string, max int, lockFor time.Duration, now time.Time) (bool, error) {
	var locked int64
	err := q.row(ctx, `UPDATE user_passwords SET failed_attempts = failed_attempts + 1,
		locked_until = CASE WHEN failed_attempts + 1 >= ? THEN ? ELSE locked_until END,
		updated_at = ?
		WHERE user_id = ? RETURNING locked_until`, max, now.Add(lockFor).UnixMicro(), now.UnixMicro(), userID).Scan(&locked)
	if err != nil {
		return false, noRows(err, "password")
	}
	return locked > now.UnixMicro(), nil
}

// UserPasswordSucceeded clears the failure count and the lock of an account.
func (q *Q) UserPasswordSucceeded(ctx context.Context, userID string, now time.Time) error {
	_, err := q.exec(ctx, "UPDATE user_passwords SET failed_attempts = 0, locked_until = 0, updated_at = ? WHERE user_id = ?", now.UnixMicro(), userID)
	return err
}

func (q *Q) DeleteSession(ctx context.Context, id string) error {
	_, err := q.exec(ctx, "DELETE FROM sessions WHERE id = ?", id)
	return err
}

func (q *Q) PurgeSessions(ctx context.Context, before time.Time) (int64, error) {
	res, err := q.exec(ctx, "DELETE FROM sessions WHERE expires_at <= ?", before.UnixMicro())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---- artifacts ----

const artifactCols = "id, owner_id, connection_id, title, format, visibility, version, desired_build, published_build, " +
	"published_byte_size, created_at, updated_at, first_published_at, deleted_at"

func scanArtifact(sc scanner) (*domain.Artifact, error) {
	var a domain.Artifact
	var desired, published sql.NullString
	var created, updated int64
	var first, deleted sql.NullInt64
	if err := sc.Scan(&a.ID, &a.OwnerID, &a.ConnectionID, &a.Title, &a.Format, &a.Visibility, &a.Version, &desired, &published,
		&a.PublishedByteSize, &created, &updated, &first, &deleted); err != nil {
		return nil, err
	}
	a.DesiredBuildID, a.PublishedBuildID = sp(desired), sp(published)
	a.CreatedAt, a.UpdatedAt = time.UnixMicro(created).UTC(), time.UnixMicro(updated).UTC()
	a.FirstPublishedAt, a.DeletedAt = tp(first), tp(deleted)
	return &a, nil
}

func (q *Q) GetArtifact(ctx context.Context, id string) (*domain.Artifact, error) {
	a, err := scanArtifact(q.row(ctx, "SELECT "+artifactCols+" FROM artifacts WHERE id = ?", id))
	if err != nil {
		return nil, noRows(err, "artifact")
	}
	return a, nil
}

func (q *Q) InsertArtifact(ctx context.Context, a *domain.Artifact) error {
	_, err := q.exec(ctx, "INSERT INTO artifacts ("+artifactCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		a.ID, a.OwnerID, a.ConnectionID, a.Title, a.Format, a.Visibility, a.Version, nullable(a.DesiredBuildID), nullable(a.PublishedBuildID),
		a.PublishedByteSize, at(&a.CreatedAt), at(&a.UpdatedAt), at(a.FirstPublishedAt), at(a.DeletedAt))
	return err
}

func (q *Q) CountArtifacts(ctx context.Context, ownerID string) (int64, error) {
	var n int64
	err := q.row(ctx, "SELECT COUNT(*) FROM artifacts WHERE owner_id = ? AND deleted_at IS NULL", ownerID).Scan(&n)
	return n, err
}

// AllArtifacts returns every artifact of every owner, closed ones included:
// storage verification and maintenance work across accounts.
func (q *Q) AllArtifacts(ctx context.Context) ([]domain.Artifact, error) {
	rows, err := q.query(ctx, "SELECT "+artifactCols+" FROM artifacts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Artifact
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ListArtifacts returns the owner's artifacts, newest first; closed links
// (soft-deleted) are left out unless asked for.
func (q *Q) ListArtifacts(ctx context.Context, ownerID string, limit, offset int, includeClosed bool) ([]domain.Artifact, error) {
	where := "owner_id = ? AND deleted_at IS NULL"
	if includeClosed {
		where = "owner_id = ?"
	}
	rows, err := q.query(ctx, "SELECT "+artifactCols+" FROM artifacts WHERE "+where+" "+
		"ORDER BY updated_at DESC, id LIMIT ? OFFSET ?", ownerID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Artifact
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ReviseArtifact accepts a new revision: bumps version, points desired_build
// at the new build and optionally retitles. It fails with ErrNotApplied when
// the version moved or the artifact is gone.
func (q *Q) ReviseArtifact(ctx context.Context, id string, expectVersion int64, desiredBuild string, title *string, now time.Time) error {
	return q.apply(ctx, "UPDATE artifacts SET version = version + 1, desired_build = ?, title = COALESCE(?, title), updated_at = ? "+
		"WHERE id = ? AND version = ? AND deleted_at IS NULL", desiredBuild, nullable(title), now.UnixMicro(), id, expectVersion)
}

func (q *Q) SetArtifactDeleted(ctx context.Context, id string, expectVersion int64, at time.Time) error {
	return q.apply(ctx, "UPDATE artifacts SET deleted_at = ?, version = version + 1, updated_at = ? "+
		"WHERE id = ? AND version = ? AND deleted_at IS NULL", at.UnixMicro(), at.UnixMicro(), id, expectVersion)
}

func (q *Q) RestoreArtifact(ctx context.Context, id string, expectVersion int64, at time.Time) error {
	return q.apply(ctx, "UPDATE artifacts SET deleted_at = NULL, version = version + 1, updated_at = ? "+
		"WHERE id = ? AND version = ? AND deleted_at IS NOT NULL", at.UnixMicro(), id, expectVersion)
}

// PublishRevision points both pointers at an already rendered revision (rollback).
func (q *Q) PublishRevision(ctx context.Context, artifactID, buildID string, expectVersion int64, size int64, now time.Time) error {
	return q.apply(ctx, "UPDATE artifacts SET published_build = ?, desired_build = ?, version = version + 1, "+
		"published_byte_size = ?, updated_at = ? WHERE id = ? AND version = ? AND deleted_at IS NULL",
		buildID, buildID, size, now.UnixMicro(), artifactID, expectVersion)
}

// ---- builds ----

const buildCols = "id, artifact_id, status, source_key, source_size, html_key, html_size, sha256, idempotency, " +
	"request_hash, error, created_at, started_at, finished_at"
const buildColsFull = "id, artifact_id, status, source_key, source_inline, source_size, html_key, html_inline, html_size, sha256, " +
	"idempotency, request_hash, error, created_at, started_at, finished_at"

func scanBuild(sc scanner, full bool) (*domain.Build, error) {
	var b domain.Build
	var sourceKey, htmlKey sql.NullString
	var sourceInline, htmlInline []byte
	var created int64
	var started, finished sql.NullInt64
	dest := []any{&b.ID, &b.ArtifactID, &b.Status, &sourceKey}
	if full {
		dest = append(dest, &sourceInline)
	}
	dest = append(dest, &b.SourceSize, &htmlKey)
	if full {
		dest = append(dest, &htmlInline)
	}
	dest = append(dest, &b.HTMLSize, &b.SHA256, &b.Idempotency, &b.RequestHash, &b.Error, &created, &started, &finished)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	b.SourceKey, b.HTMLKey = sourceKey.String, htmlKey.String
	b.SourceInline, b.HTMLInline = sourceInline, htmlInline
	b.CreatedAt = time.UnixMicro(created).UTC()
	b.StartedAt, b.FinishedAt = tp(started), tp(finished)
	return &b, nil
}

func (q *Q) InsertBuild(ctx context.Context, b *domain.Build) error {
	_, err := q.exec(ctx, "INSERT INTO builds ("+buildColsFull+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		b.ID, b.ArtifactID, b.Status, nullable(ptr(b.SourceKey)), nullBody(b.SourceInline), b.SourceSize,
		nullable(ptr(b.HTMLKey)), nullBody(b.HTMLInline), b.HTMLSize, b.SHA256, b.Idempotency, b.RequestHash, b.Error,
		at(&b.CreatedAt), at(b.StartedAt), at(b.FinishedAt))
	return err
}

func (q *Q) GetBuild(ctx context.Context, id string) (*domain.Build, error) {
	b, err := scanBuild(q.row(ctx, "SELECT "+buildColsFull+" FROM builds WHERE id = ?", id), true)
	if err != nil {
		return nil, noRows(err, "build")
	}
	return b, nil
}

func (q *Q) GetBuildMeta(ctx context.Context, id string) (*domain.Build, error) {
	b, err := scanBuild(q.row(ctx, "SELECT "+buildCols+" FROM builds WHERE id = ?", id), false)
	if err != nil {
		return nil, noRows(err, "build")
	}
	return b, nil
}

func (q *Q) BuildByIdempotency(ctx context.Context, idem string) (*domain.Build, error) {
	b, err := scanBuild(q.row(ctx, "SELECT "+buildCols+" FROM builds WHERE idempotency = ?", idem), false)
	if err != nil {
		return nil, noRows(err, "build")
	}
	return b, nil
}

func (q *Q) ListBuildsByStatus(ctx context.Context, status domain.BuildStatus, limit int) ([]domain.Build, error) {
	rows, err := q.query(ctx, "SELECT "+buildCols+" FROM builds WHERE status = ? ORDER BY created_at, id LIMIT ?", status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Build
	for rows.Next() {
		b, err := scanBuild(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (q *Q) ListBuildsByArtifact(ctx context.Context, artifactID string, limit int) ([]domain.Build, error) {
	rows, err := q.query(ctx, "SELECT "+buildCols+" FROM builds WHERE artifact_id = ? AND source_size > 0 "+
		"ORDER BY created_at DESC, id LIMIT ?", artifactID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Build
	for rows.Next() {
		b, err := scanBuild(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// ListSucceededBuilds returns the artifact's successful revisions that still
// have content, newest first.
func (q *Q) ListSucceededBuilds(ctx context.Context, artifactID string, limit int) ([]domain.Build, error) {
	rows, err := q.query(ctx, "SELECT "+buildCols+" FROM builds WHERE artifact_id = ? AND status = ? AND source_size > 0 "+
		"ORDER BY created_at DESC, id LIMIT ?", artifactID, domain.BuildSucceeded, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Build
	for rows.Next() {
		b, err := scanBuild(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// BuildBodyRef is a build's body bookkeeping without the bodies: keys, sizes
// and whether a body lives inline in the row. Storage verification reads this
// instead of loading every body into memory.
type BuildBodyRef struct {
	ID           string
	ArtifactID   string
	Status       domain.BuildStatus
	SourceKey    string
	SourceSize   int64
	SourceInline bool
	HTMLKey      string
	HTMLSize     int64
	HTMLInline   bool
}

// BuildBodyRefs returns the body bookkeeping of every build, in id order.
func (q *Q) BuildBodyRefs(ctx context.Context) ([]BuildBodyRef, error) {
	rows, err := q.query(ctx, "SELECT id, artifact_id, status, source_key, source_size, "+
		"CASE WHEN source_inline IS NULL THEN 0 ELSE 1 END, html_key, html_size, "+
		"CASE WHEN html_inline IS NULL THEN 0 ELSE 1 END FROM builds ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BuildBodyRef
	for rows.Next() {
		var b BuildBodyRef
		var sourceKey, htmlKey sql.NullString
		if err := rows.Scan(&b.ID, &b.ArtifactID, &b.Status, &sourceKey, &b.SourceSize, &b.SourceInline,
			&htmlKey, &b.HTMLSize, &b.HTMLInline); err != nil {
			return nil, err
		}
		b.SourceKey, b.HTMLKey = sourceKey.String, htmlKey.String
		out = append(out, b)
	}
	return out, rows.Err()
}

// ClearBuildBodies frees a revision's content and keeps the row as a
// tombstone: it stays in history but can no longer be served or restored.
func (q *Q) ClearBuildBodies(ctx context.Context, id string) error {
	return q.ClearBuildBodiesTo(ctx, id, domain.BuildSucceeded, domain.BuildPruned)
}

// ClearBuildBodiesTo frees a build's content and error text and moves it from
// one status to another, keeping the row. Only a row that still has something
// to free is touched: ErrNotApplied means the row is gone, has moved on, or
// another pass got there first — the caller must not return its quota twice.
func (q *Q) ClearBuildBodiesTo(ctx context.Context, id string, from, to domain.BuildStatus) error {
	return q.apply(ctx, "UPDATE builds SET status = ?, source_key = NULL, source_inline = NULL, source_size = 0, "+
		"html_key = NULL, html_inline = NULL, html_size = 0, error = '' WHERE id = ? AND status = ? AND "+
		"(source_key IS NOT NULL OR source_inline IS NOT NULL OR source_size > 0 OR html_key IS NOT NULL OR "+
		"html_inline IS NOT NULL OR html_size > 0 OR error <> '')", to, id, from)
}

// ListFinishedBuildsBefore returns failed or cancelled builds that ended
// before the given time and still hold something to free, oldest first. The
// end time is the recorded finish, or the creation for a build that never
// started.
func (q *Q) ListFinishedBuildsBefore(ctx context.Context, before time.Time, limit int) ([]domain.Build, error) {
	rows, err := q.query(ctx, "SELECT "+buildColsFull+" FROM builds WHERE status IN (?, ?) AND "+
		"COALESCE(finished_at, created_at) < ? AND "+
		"(source_key IS NOT NULL OR source_inline IS NOT NULL OR source_size > 0 OR html_key IS NOT NULL OR "+
		"html_inline IS NOT NULL OR html_size > 0 OR error <> '') ORDER BY COALESCE(finished_at, created_at), id LIMIT ?",
		domain.BuildFailed, domain.BuildCancelled, before.UnixMicro(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Build
	for rows.Next() {
		b, err := scanBuild(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// ListBuildsOf returns every build of the artifact with its bodies, whatever
// its status: what a final deletion has to free.
func (q *Q) ListBuildsOf(ctx context.Context, artifactID string) ([]domain.Build, error) {
	rows, err := q.query(ctx, "SELECT "+buildColsFull+" FROM builds WHERE artifact_id = ? ORDER BY created_at, id", artifactID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Build
	for rows.Next() {
		b, err := scanBuild(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// ListClosedBefore returns artifacts whose link was closed before the given
// time, oldest first: candidates for a final deletion.
func (q *Q) ListClosedBefore(ctx context.Context, before time.Time, limit int) ([]domain.Artifact, error) {
	rows, err := q.query(ctx, "SELECT "+artifactCols+" FROM artifacts WHERE deleted_at IS NOT NULL AND deleted_at < ? "+
		"ORDER BY deleted_at, id LIMIT ?", before.UnixMicro(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Artifact
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// DeleteArtifact removes an artifact that has been closed since before the
// given time, together with its builds. The closed-since check is part of the
// statement: ErrNotApplied means the artifact was restored, is younger than
// that, or another pass deleted it — nothing changed.
func (q *Q) DeleteArtifact(ctx context.Context, id string, closedBefore time.Time) error {
	if err := q.apply(ctx, "DELETE FROM artifacts WHERE id = ? AND deleted_at IS NOT NULL AND deleted_at < ?",
		id, closedBefore.UnixMicro()); err != nil {
		return err
	}
	_, err := q.exec(ctx, "DELETE FROM builds WHERE artifact_id = ?", id)
	return err
}

// HitRateLimit counts one request of a scope for a client inside the window
// that starts at windowStart, and returns the count after it. A row from an
// earlier window restarts at one: the budget comes back by itself when the
// window passes, whatever replica serves the next request.
func (q *Q) HitRateLimit(ctx context.Context, scope, client string, windowStart time.Time) (int, error) {
	var count int
	err := q.row(ctx, "INSERT INTO rate_limits (scope, client, window_start, count) VALUES (?, ?, ?, 1) "+
		"ON CONFLICT (scope, client) DO UPDATE SET count = CASE WHEN rate_limits.window_start = excluded.window_start "+
		"THEN rate_limits.count + 1 ELSE 1 END, window_start = excluded.window_start RETURNING count",
		scope, client, windowStart.UnixMicro()).Scan(&count)
	return count, err
}

// PurgeRateLimits drops the windows that ended before the given time, so the
// table holds only the clients of the current window.
func (q *Q) PurgeRateLimits(ctx context.Context, before time.Time) (int64, error) {
	res, err := q.exec(ctx, "DELETE FROM rate_limits WHERE window_start < ?", before.UnixMicro())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountRateLimitClients is how many clients the limiter currently tracks, per
// scope: one for every client it can tell apart.
func (q *Q) CountRateLimitClients(ctx context.Context) (map[string]int64, error) {
	rows, err := q.query(ctx, "SELECT scope, COUNT(*) FROM rate_limits GROUP BY scope")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var scope string
		var n int64
		if err := rows.Scan(&scope, &n); err != nil {
			return nil, err
		}
		out[scope] = n
	}
	return out, rows.Err()
}

// ClaimMaintenance records a maintenance pass at now and reports whether this
// caller may run it: the first caller in every period wins, so two worker
// replicas run one pass between them, and a restart does not add a pass.
func (q *Q) ClaimMaintenance(ctx context.Context, now time.Time, every time.Duration) (bool, error) {
	res, err := q.exec(ctx, "INSERT INTO heartbeats (name, ts) VALUES (?, ?) "+
		"ON CONFLICT(name) DO UPDATE SET ts = excluded.ts WHERE heartbeats.ts <= ?",
		"maintenance", now.UnixMicro(), now.Add(-every).UnixMicro())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// OldestBuildCreatedAt is when the oldest build of a status was created; nil
// when there is none. Metrics read the queue's age from it.
func (q *Q) OldestBuildCreatedAt(ctx context.Context, status domain.BuildStatus) (*time.Time, error) {
	var created sql.NullInt64
	if err := q.row(ctx, "SELECT MIN(created_at) FROM builds WHERE status = ?", status).Scan(&created); err != nil {
		return nil, err
	}
	if !created.Valid {
		return nil, nil
	}
	t := time.UnixMicro(created.Int64).UTC()
	return &t, nil
}

func (q *Q) CountBuildsByStatus(ctx context.Context, status domain.BuildStatus) (int64, error) {
	var n int64
	err := q.row(ctx, "SELECT COUNT(*) FROM builds WHERE status = ?", status).Scan(&n)
	return n, err
}

// AttachSource completes a staging build, making it visible to the worker.
func (q *Q) AttachSource(ctx context.Context, id, key string, inline []byte, size int64) error {
	return q.apply(ctx, "UPDATE builds SET source_key = ?, source_inline = ?, source_size = ?, status = ? "+
		"WHERE id = ? AND status = ?", nullable(ptr(key)), nullBody(inline), size, domain.BuildQueued, id, domain.BuildStaging)
}

// SetBuildState is a compare-and-set transition; nil times leave the column alone.
func (q *Q) SetBuildState(ctx context.Context, id string, from, to domain.BuildStatus, startedAt, finishedAt *time.Time, errMsg string) error {
	// Arguments follow the SET clause order: status, error, then whichever
	// timestamps are present.
	setStart, setEnd := "", ""
	args := []any{to, errMsg}
	if startedAt != nil {
		setStart = ", started_at = ?"
		args = append(args, startedAt.UnixMicro())
	}
	if finishedAt != nil {
		setEnd = ", finished_at = ?"
		args = append(args, finishedAt.UnixMicro())
	}
	args = append(args, id, from)
	return q.apply(ctx, "UPDATE builds SET status = ?, error = ?"+setStart+setEnd+" WHERE id = ? AND status = ?", args...)
}

// AttachResult stores a rendered page and marks the build succeeded.
func (q *Q) AttachResult(ctx context.Context, id, htmlKey string, inline []byte, size int64, now time.Time) error {
	return q.apply(ctx, "UPDATE builds SET html_key = ?, html_inline = ?, html_size = ?, status = ?, error = '', finished_at = ? "+
		"WHERE id = ? AND status = ?", nullable(ptr(htmlKey)), nullBody(inline), size, domain.BuildSucceeded, now.UnixMicro(), id, domain.BuildRunning)
}

// PublishIfDesired flips the artifact's published pointer only while this
// build is still the one the artifact wants.
func (q *Q) PublishIfDesired(ctx context.Context, buildID string, size int64, now time.Time) (bool, error) {
	err := q.apply(ctx, "UPDATE artifacts SET published_build = ?, published_byte_size = ?, updated_at = ?, "+
		"first_published_at = COALESCE(first_published_at, ?) "+
		"WHERE id = (SELECT artifact_id FROM builds WHERE id = ?) AND deleted_at IS NULL AND desired_build = ?",
		buildID, size, now.UnixMicro(), now.UnixMicro(), buildID, buildID)
	if errors.Is(err, ErrNotApplied) {
		return false, nil
	}
	return err == nil, err
}

func (q *Q) Heartbeat(ctx context.Context, name string, now time.Time) error {
	_, err := q.exec(ctx, "INSERT INTO heartbeats (name, ts) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET ts = excluded.ts",
		name, now.UnixMicro())
	return err
}

func (q *Q) HeartbeatOf(ctx context.Context, name string) (*time.Time, error) {
	var ts sql.NullInt64
	if err := q.row(ctx, "SELECT ts FROM heartbeats WHERE name = ?", name).Scan(&ts); err != nil {
		return nil, noRows(err, "heartbeat")
	}
	return tp(ts), nil
}

// ListUsers returns every account, oldest first.
func (q *Q) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := q.query(ctx, "SELECT "+userCols+" FROM users ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}
