// Package accounts manages users, external identities and agent connections.
package accounts

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

type Deps struct {
	Store         store.Store
	AdminEmails   []string
	AllowSignup   bool
	DefaultPATTTL time.Duration
	MaxPATTTL     time.Duration
	Now           func() time.Time
}

type Accounts struct{ d Deps }

func New(d Deps) *Accounts {
	if d.DefaultPATTTL == 0 {
		d.DefaultPATTTL = 90 * 24 * time.Hour
	}
	if d.MaxPATTTL == 0 {
		d.MaxPATTTL = 365 * 24 * time.Hour
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Accounts{d: d}
}

func (a *Accounts) now() time.Time { return a.d.Now().UTC() }

func (a *Accounts) rolesFor(email string) []domain.Role {
	for _, e := range a.d.AdminEmails {
		if domain.NormalizeEmail(e) == email {
			return []domain.Role{domain.RoleAdmin}
		}
	}
	return nil
}

// Provision binds an external identity to a local user, creating the user
// when signup is allowed, and refreshes roles from the identity.
func (a *Accounts) Provision(ctx context.Context, id auth.Identity) (*domain.User, error) {
	if id.Issuer == "" || id.Subject == "" {
		return nil, domain.Badf("identity is incomplete")
	}
	email := domain.NormalizeEmail(id.Email)
	if email == "" {
		email = domain.NormalizeEmail(id.Subject)
	}
	var user *domain.User
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		roles := append([]domain.Role(nil), id.Roles...)
		if extra := a.rolesFor(email); len(extra) > 0 {
			roles = append(roles, extra...)
		}
		if roles == nil {
			roles = []domain.Role{}
		}
		now := a.now()
		if userID, err := q.Identity(ctx, id.Issuer, id.Subject); err == nil {
			if user, err = q.GetUser(ctx, userID); err != nil {
				return err
			}
		} else if !domain.IsKind(err, domain.KindNotFound) {
			return err
		} else if existing, err := q.UserByEmail(ctx, email); err == nil && existing.Email != "" {
			// Only a provider that verified the email may adopt an account.
			if id.Email == "" && id.Subject != "" {
				return domain.E(domain.KindForbidden, "this account exists but is not linked to your identity")
			}
			user = existing
		} else if !domain.IsKind(err, domain.KindNotFound) {
			return err
		} else {
			if !a.d.AllowSignup {
				return domain.E(domain.KindForbidden, "no account exists for this identity; ask an administrator to create one")
			}
			user = &domain.User{ID: domain.NewID(), Email: email, DisplayName: clip(id.Name, 200), Roles: roles, CreatedAt: now}
			id2, err := q.UpsertUser(ctx, user)
			if err != nil {
				return err
			}
			user.ID = id2
		}
		user.Roles = mergeRoles(user.Roles, roles)
		if err := q.LinkIdentity(ctx, id.Issuer, id.Subject, user.ID, now); err != nil {
			return err
		}
		// The login is logged with the identity it established; nothing about
		// the credentials goes in.
		via := id.Via
		if via == "" {
			via = id.Issuer
		}
		return q.InsertAudit(ctx, &domain.AuditEntry{ID: domain.NewID(), AccountID: user.ID, Via: via, Action: domain.AuditLogin, At: now})
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

func mergeRoles(base, extra []domain.Role) []domain.Role {
	seen := map[domain.Role]bool{}
	var out []domain.Role
	for _, r := range append(append([]domain.Role(nil), base...), extra...) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// CreatePAT issues a personal token; only its hash is stored. The issue is
// logged for the account, with the label and never the value; via names how
// the request came (session, cli).
func (a *Accounts) CreatePAT(ctx context.Context, userID, label string, ttl time.Duration, via string) (string, *domain.Connection, error) {
	label = clip(strings.TrimSpace(label), 100)
	if label == "" {
		return "", nil, domain.Badf("label (1..100 characters) is required")
	}
	if ttl <= 0 {
		ttl = a.d.DefaultPATTTL
	}
	if ttl > a.d.MaxPATTTL {
		return "", nil, domain.Badf("token lifetime must not exceed %s", a.d.MaxPATTTL)
	}
	token, hash, err := auth.NewToken(auth.TokenPrefix)
	if err != nil {
		return "", nil, err
	}
	now := a.now()
	expires := now.Add(ttl)
	conn := &domain.Connection{ID: domain.NewID(), UserID: userID, Kind: domain.ConnectionPAT, Label: label, TokenHash: &hash, CreatedAt: now, ExpiresAt: &expires}
	if err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if err := q.InsertConnection(ctx, conn); err != nil {
			return err
		}
		return q.InsertAudit(ctx, &domain.AuditEntry{ID: domain.NewID(), AccountID: userID, Via: via, Action: domain.AuditTokenCreate, TargetID: conn.ID, Detail: label, At: now})
	}); err != nil {
		return "", nil, err
	}
	return token, conn, nil
}

// ListConnections returns the user's live connections; token values are never included.
func (a *Accounts) ListConnections(ctx context.Context, userID string) ([]domain.Connection, error) {
	var out []domain.Connection
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		out, err = q.ListConnections(ctx, userID)
		return err
	})
	return out, err
}

// RevokeConnection retires a connection of the user. The first revocation is
// logged; a repeated one changes nothing and is not logged again.
func (a *Accounts) RevokeConnection(ctx context.Context, userID, id, via string) error {
	return a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		conn, err := q.GetConnection(ctx, id)
		if err != nil {
			return domain.NotFound("connection")
		}
		if conn.UserID != userID {
			return domain.NotFound("connection")
		}
		now := a.now()
		if err := q.RevokeConnection(ctx, id, now); err != nil {
			return err
		}
		if conn.RevokedAt != nil {
			return nil
		}
		return q.InsertAudit(ctx, &domain.AuditEntry{ID: domain.NewID(), AccountID: userID, Via: via, Action: domain.AuditTokenRevoke, TargetID: id, Detail: conn.Label, At: now})
	})
}

// RecordLogin logs a login that established no database row of its own (the
// loopback dev login).
func (a *Accounts) RecordLogin(ctx context.Context, userID, via string) error {
	return a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		return q.InsertAudit(ctx, &domain.AuditEntry{ID: domain.NewID(), AccountID: userID, Via: via, Action: domain.AuditLogin, At: a.now()})
	})
}

// Audit returns the account's entries, newest first, and how many there are
// for the filter. An empty action means every action.
func (a *Accounts) Audit(ctx context.Context, userID string, action domain.AuditAction, limit, offset int) ([]domain.AuditEntry, int, error) {
	var out []domain.AuditEntry
	var total int
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		if out, err = q.ListAudit(ctx, userID, action, limit, offset); err != nil {
			return err
		}
		total, err = q.CountAudit(ctx, userID, action)
		return err
	})
	return out, total, err
}

// OAuthConnection finds or creates the connection standing for an OAuth client.
func (a *Accounts) OAuthConnection(ctx context.Context, userID, clientID string) (*domain.Connection, error) {
	if clientID == "" {
		clientID = "oauth"
	}
	var conn *domain.Connection
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if c, err := q.ConnectionByClient(ctx, userID, clientID); err == nil {
			conn = c
			return nil
		} else if !domain.IsKind(err, domain.KindNotFound) {
			return err
		}
		conn = &domain.Connection{ID: domain.NewID(), UserID: userID, Kind: domain.ConnectionOAuth, Label: "OAuth client " + clientID, ClientID: &clientID, CreatedAt: a.now()}
		return q.InsertConnection(ctx, conn)
	})
	if err != nil && domain.IsKind(err, domain.KindNotFound) {
		return nil, err
	}
	return conn, err
}

// SystemConnection is the connection that publishes on the user's behalf
// without an agent. Its id is derived from the user id, so two concurrent
// first logins cannot create a pair.
func (a *Accounts) SystemConnection(ctx context.Context, userID string) (*domain.Connection, error) {
	conn := &domain.Connection{ID: "system:" + userID, UserID: userID, Kind: domain.ConnectionSystem, Label: "Системное подключение", CreatedAt: a.now()}
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if existing, err := q.ConnectionByKind(ctx, userID, domain.ConnectionSystem); err == nil {
			*conn = *existing
			return nil
		} else if !domain.IsKind(err, domain.KindNotFound) {
			return err
		}
		if err := q.InsertConnection(ctx, conn); err != nil {
			// Lost a race with a concurrent login: adopt the winner's row.
			existing, err2 := q.ConnectionByKind(ctx, userID, domain.ConnectionSystem)
			if err2 != nil {
				return err
			}
			*conn = *existing
		}
		return nil
	})
	return conn, err
}

// Touch records that a connection was used.
func (a *Accounts) Touch(ctx context.Context, connectionID string) {
	if connectionID == "" {
		return
	}
	_ = a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		return q.TouchConnection(ctx, connectionID, a.now())
	})
}

// ErrTaken marks an email that already has an account.
var ErrTaken = errors.New("an account with this email already exists")

// CreateUser is the CLI bootstrap: it creates an account or fails if one exists.
func (a *Accounts) CreateUser(ctx context.Context, email, name string) (*domain.User, error) {
	email = domain.NormalizeEmail(email)
	if email == "" || !strings.Contains(email, "@") {
		return nil, domain.Badf("a valid email is required")
	}
	user := &domain.User{ID: domain.NewID(), Email: email, DisplayName: clip(name, 200), Roles: a.rolesFor(email), CreatedAt: a.now()}
	if user.Roles == nil {
		user.Roles = []domain.Role{}
	}
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if _, err := q.UserByEmail(ctx, email); err == nil {
			return ErrTaken
		} else if !domain.IsKind(err, domain.KindNotFound) {
			return err
		}
		id, err := q.UpsertUser(ctx, user)
		user.ID = id
		return err
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

// SetPassword gives an account a password for the built-in login and lifts
// its lock.
func (a *Accounts) SetPassword(ctx context.Context, userID, hash string) error {
	return a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		return q.SetUserPassword(ctx, userID, hash, a.now())
	})
}

// FindUser resolves a user by id or email.
func (a *Accounts) FindUser(ctx context.Context, idOrEmail string) (*domain.User, error) {
	var user *domain.User
	err := a.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if u, err := q.GetUser(ctx, idOrEmail); err == nil {
			user = u
			return nil
		}
		u, err := q.UserByEmail(ctx, domain.NormalizeEmail(idOrEmail))
		if err != nil {
			return domain.NotFound("user")
		}
		user = u
		return nil
	})
	return user, err
}

func clip(s string, n int) string {
	for len(s) > n {
		s = s[:n]
		for n > 0 && s[n-1]&0xC0 == 0x80 {
			s = s[:len(s)-1]
		}
		break
	}
	return s
}
