// Package auth resolves request credentials into a Principal and manages
// dashboard sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

const (
	KindHuman = "human"
	KindAgent = "agent"
	// TokenPrefix marks personal tokens so secret scanners can recognize them.
	TokenPrefix = "afp_"
)

// Principal is the authenticated caller.
type Principal struct {
	UserID string
	Kind   string // human | agent
	Email  string
	Name   string
	Roles  []domain.Role
	// ConnectionID is set for agents: the personal token or OAuth client in use.
	ConnectionID string
	// Via records how the principal was established: pat, oauth, session, oidc, ldap.
	Via string
}

func (p *Principal) IsAdmin() bool {
	for _, r := range p.Roles {
		if r == domain.RoleAdmin {
			return true
		}
	}
	return false
}

// TokenVerifier validates a bearer token.
type TokenVerifier interface {
	Verify(ctx context.Context, token string) (*Principal, error)
}

// ErrUnauthorized is the only error callers should surface for a bad token.
var ErrUnauthorized = domain.E(domain.KindUnauthorized, "invalid or expired credentials")

// Chain tries verifiers in order and returns the first principal.
type Chain []TokenVerifier

func (c Chain) Verify(ctx context.Context, token string) (*Principal, error) {
	for _, v := range c {
		p, err := v.Verify(ctx, token)
		if err == nil && p != nil {
			return p, nil
		}
		if !errors.Is(err, ErrUnauthorized) {
			slog.WarnContext(ctx, "token verifier failed", "err", err)
		}
	}
	return nil, ErrUnauthorized
}

type principalKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal stored by the auth middleware.
func PrincipalFrom(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(*Principal)
	return p, ok && p != nil
}

// BearerToken extracts an Authorization: Bearer value.
func BearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && (h[:7] == "Bearer " || h[:7] == "bearer ") {
		if t := h[7:]; t != "" {
			return t, true
		}
	}
	return "", false
}

// NewToken returns a fresh random token and its storage hash.
func NewToken(prefix string) (token, hash string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(buf)
	return token, HashToken(token), nil
}

func HashToken(token string) string {
	s := sha256.Sum256([]byte(token))
	return hex.EncodeToString(s[:])
}

// PATVerifier resolves personal tokens.
type PATVerifier struct {
	Store store.Store
	// Touch is told about a connection's use at most once per interval.
	Touch    func(connectionID string)
	Interval time.Duration
	now      func() time.Time
	mu       sync.Mutex
	seen     map[string]time.Time
}

func NewPATVerifier(st store.Store, now func() time.Time) *PATVerifier {
	if now == nil {
		now = time.Now
	}
	return &PATVerifier{Store: st, Interval: 5 * time.Minute, now: now, seen: map[string]time.Time{}}
}

func (v *PATVerifier) Verify(ctx context.Context, token string) (*Principal, error) {
	if len(token) < len(TokenPrefix)+20 || token[:len(TokenPrefix)] != TokenPrefix {
		return nil, ErrUnauthorized
	}
	var p *Principal
	err := v.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		c, err := q.ConnectionByTokenHash(ctx, HashToken(token), v.now().UTC())
		if err != nil {
			return err
		}
		u, err := q.GetUser(ctx, c.UserID)
		if err != nil {
			return err
		}
		p = &Principal{UserID: u.ID, Kind: KindAgent, Email: u.Email, Name: c.Label, Roles: u.Roles, ConnectionID: c.ID, Via: "pat"}
		return nil
	})
	if err != nil {
		return nil, ErrUnauthorized
	}
	v.note(ctx, p.ConnectionID)
	return p, nil
}

func (v *PATVerifier) note(ctx context.Context, id string) {
	if v.Touch == nil {
		return
	}
	v.mu.Lock()
	last, ok := v.seen[id]
	due := !ok || v.now().Sub(last) >= v.Interval
	if due {
		v.seen[id] = v.now()
	}
	v.mu.Unlock()
	if due {
		v.Touch(id)
	}
}

// Identity is an external identity before the web layer binds it to a user.
type Identity struct {
	Issuer  string
	Subject string
	Email   string
	Name    string
	Roles   []domain.Role
	Via     string
}

// LoginProvider is one dashboard login method.
type LoginProvider interface {
	// Name is the provider id used in the login URL: oidc, ldap.
	Name() string
	// Begin starts the flow: redirect to the IdP or render a form. next is a
	// site-relative path to return to afterwards.
	Begin(w http.ResponseWriter, r *http.Request, next string) error
	// CallbackPath is where the flow resumes, e.g. /login/oidc/callback.
	CallbackPath() string
	// Finish completes the flow and returns the identity plus the next path.
	Finish(w http.ResponseWriter, r *http.Request) (*Identity, string, error)
}

// FormLogin marks a provider whose flow is a form posted back to its own
// path (ldap, password). The web layer then requires the CSRF token on that
// POST and hands the token to Begin in the X-CSRF-Token header.
type FormLogin interface {
	FormLogin() bool
}

// LoginField is one input of a login form the site page draws.
type LoginField struct {
	Name         string
	Label        string
	Type         string // email, text or password
	Autocomplete string
	Autofocus    bool
}

// LoginForm is the form a provider asks the login page to draw for it.
type LoginForm struct {
	Fields []LoginField
	Button string
}

// LoginFormProvider marks a form-login provider whose form the login page
// draws in the site's style: the provider brings no page of its own, Begin
// only leads back to the login page, and a refused login returns to it.
type LoginFormProvider interface {
	FormLogin
	// LoginForm draws the form in the reader's language ("ru" or "en").
	LoginForm(lang string) LoginForm
}

// ---- dashboard sessions ----

const (
	SessionCookie = "aifolio_session"
	CSRFCookie    = "aifolio_csrf"
	csrfLen       = 32
)

// csrfEncoded is the token's length in the cookie: the random bytes,
// base64-encoded. Comparing the cookie with csrfLen itself never matched,
// so every page minted a new token and broke any form opened before it.
var csrfEncoded = base64.RawURLEncoding.EncodedLen(csrfLen)

// SessionManager issues cookie sessions backed by the metadata store.
type SessionManager struct {
	Store  store.Store
	Secure bool
	TTL    time.Duration
	Now    func() time.Time
}

func (m *SessionManager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func random(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func (m *SessionManager) setCookie(w http.ResponseWriter, name, value string, maxAge int, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: httpOnly,
		Secure:   m.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// Start creates a session for the user and sets the cookie.
func (m *SessionManager) Start(w http.ResponseWriter, r *http.Request, userID string) error {
	token, hash, err := NewToken("")
	if err != nil {
		return err
	}
	now := m.now()
	sess := &domain.Session{ID: domain.NewID(), UserID: userID, TokenHash: hash, CreatedAt: now, ExpiresAt: now.Add(m.TTL)}
	if err := m.Store.InTx(r.Context(), func(ctx context.Context, q *store.Q) error {
		return q.InsertSession(ctx, sess)
	}); err != nil {
		return err
	}
	m.setCookie(w, SessionCookie, token, int(m.TTL.Seconds()), true)
	return nil
}

var ErrNoSession = errors.New("no session")

// Load resolves the session cookie.
func (m *SessionManager) Load(r *http.Request) (*domain.Session, *domain.User, error) {
	ck, err := r.Cookie(SessionCookie)
	if err != nil || ck.Value == "" {
		return nil, nil, ErrNoSession
	}
	var sess *domain.Session
	var user *domain.User
	err = m.Store.InTx(r.Context(), func(ctx context.Context, q *store.Q) error {
		s, err := q.SessionByTokenHash(ctx, HashToken(ck.Value), m.now())
		if err != nil {
			return err
		}
		u, err := q.GetUser(ctx, s.UserID)
		if err != nil {
			return err
		}
		sess, user = s, u
		return nil
	})
	if err != nil {
		return nil, nil, ErrNoSession
	}
	return sess, user, nil
}

// Logout drops the session and its cookie.
func (m *SessionManager) Logout(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie(SessionCookie); err == nil && ck.Value != "" {
		_ = m.Store.InTx(r.Context(), func(ctx context.Context, q *store.Q) error {
			if s, err := q.SessionByTokenHash(ctx, HashToken(ck.Value), m.now()); err == nil {
				return q.DeleteSession(ctx, s.ID)
			}
			return nil
		})
	}
	m.setCookie(w, SessionCookie, "", -1, true)
}

// EnsureCSRF returns the double-submit token, setting the cookie when absent.
func (m *SessionManager) EnsureCSRF(w http.ResponseWriter, r *http.Request) string {
	if ck, err := r.Cookie(CSRFCookie); err == nil && len(ck.Value) == csrfEncoded {
		return ck.Value
	}
	t := random(csrfLen)
	m.setCookie(w, CSRFCookie, t, int((7 * 24 * time.Hour).Seconds()), false)
	return t
}

// CheckCSRF validates the token submitted with a state-changing request.
func (m *SessionManager) CheckCSRF(r *http.Request) error {
	ck, err := r.Cookie(CSRFCookie)
	if err != nil || ck.Value == "" {
		return domain.E(domain.KindForbidden, "missing csrf cookie")
	}
	got := r.PostFormValue("_csrf")
	if got == "" {
		got = r.Header.Get("X-CSRF-Token")
	}
	if got == "" || got != ck.Value {
		return domain.E(domain.KindForbidden, "csrf token mismatch")
	}
	return nil
}
