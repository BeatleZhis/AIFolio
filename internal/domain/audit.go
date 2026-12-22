package domain

import "time"

// AuditAction is a change the audit log records. Reading is never logged.
type AuditAction string

const (
	AuditLogin       AuditAction = "login"
	AuditClose       AuditAction = "close"
	AuditRestore     AuditAction = "restore"
	AuditRollback    AuditAction = "rollback"
	AuditTokenCreate AuditAction = "token_create"
	AuditTokenRevoke AuditAction = "token_revoke"
)

// AuditActions lists the actions in the order the dashboard shows them.
var AuditActions = []AuditAction{AuditLogin, AuditClose, AuditRestore, AuditRollback, AuditTokenCreate, AuditTokenRevoke}

// ValidAuditAction reports whether the action is in the dictionary.
func ValidAuditAction(a AuditAction) bool {
	for _, known := range AuditActions {
		if known == a {
			return true
		}
	}
	return false
}

// AuditEntry is one recorded action: who did it (the account, and the
// connection the request came through), what was done, over what, and when.
// It never carries a secret: token values, passwords and document texts stay
// out, and Detail holds at most a label or an id.
type AuditEntry struct {
	ID           string
	AccountID    string
	ConnectionID string
	// Via is how the actor was established: pat, oauth, session, cli, or the
	// login provider for a login entry.
	Via    string
	Action AuditAction
	// TargetID is the artifact or connection the action changed; "" for a login.
	TargetID string
	Detail   string
	At       time.Time
}
