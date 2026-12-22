package store

import (
	"context"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

// InsertAudit records an action. Call it in the transaction that performs the
// action: an action that rolls back leaves no entry.
func (q *Q) InsertAudit(ctx context.Context, e *domain.AuditEntry) error {
	_, err := q.exec(ctx, "INSERT INTO audit_log (id, account_id, connection_id, via, action, target_id, detail, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		e.ID, e.AccountID, e.ConnectionID, e.Via, e.Action, e.TargetID, e.Detail, e.At.UnixMicro())
	return err
}

// ListAudit returns the account's entries, newest first. An empty action
// means every action.
func (q *Q) ListAudit(ctx context.Context, accountID string, action domain.AuditAction, limit, offset int) ([]domain.AuditEntry, error) {
	query := "SELECT id, account_id, connection_id, via, action, target_id, detail, at FROM audit_log WHERE account_id = ?"
	args := []any{accountID}
	if action != "" {
		query += " AND action = ?"
		args = append(args, action)
	}
	query += " ORDER BY at DESC, id LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := q.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.AuditEntry
	for rows.Next() {
		var e domain.AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &e.AccountID, &e.ConnectionID, &e.Via, &e.Action, &e.TargetID, &e.Detail, &at); err != nil {
			return nil, err
		}
		e.At = time.UnixMicro(at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// CountAudit is how many entries the account has, for one action or for all.
func (q *Q) CountAudit(ctx context.Context, accountID string, action domain.AuditAction) (int, error) {
	query := "SELECT COUNT(*) FROM audit_log WHERE account_id = ?"
	args := []any{accountID}
	if action != "" {
		query += " AND action = ?"
		args = append(args, action)
	}
	var n int
	err := q.row(ctx, query, args...).Scan(&n)
	return n, err
}

// DeleteAuditBefore drops up to limit entries older than the cutoff. The
// bound keeps one pass short; what is left waits for the next pass.
func (q *Q) DeleteAuditBefore(ctx context.Context, before time.Time, limit int) (int64, error) {
	res, err := q.exec(ctx, "DELETE FROM audit_log WHERE id IN (SELECT id FROM audit_log WHERE at < ? LIMIT ?)", before.UnixMicro(), limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
