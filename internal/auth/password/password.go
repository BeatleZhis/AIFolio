// Package password is the built-in dashboard login: an email and a password
// that an administrator sets. It needs no identity provider, which is what
// makes the single-pod installation usable on its own.
package password

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

const (
	// PBKDF2-HMAC-SHA256 with 600,000 rounds: the work factor OWASP requires
	// of PBKDF2 when a memory-hard function is not used. It comes from the
	// standard library, so the service takes no dependency for it, and one
	// guess costs a measurable fraction of a second on a small core.
	iterations = 600_000
	saltLen    = 16
	keyLen     = 32

	// MinLen and MaxLen bound a password an administrator may set.
	MinLen = 8
	MaxLen = 1024

	defaultMaxFailures = 5
	defaultLockFor     = 15 * time.Minute

	issuer = "password"
)

// ErrLoginFailed is all a caller learns about a refused login.
var ErrLoginFailed = domain.E(domain.KindUnauthorized, "invalid email or password")

// Valid reports whether a password may be set.
func Valid(password string) bool {
	return len(password) >= MinLen && len(password) <= MaxLen
}

// Hash derives what is stored for a password.
func Hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyLen)
	if err != nil {
		return "", err
	}
	return encode(salt, key), nil
}

func encode(salt, key []byte) string {
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawURLEncoding.EncodeToString(salt), base64.RawURLEncoding.EncodeToString(key))
}

// Verify checks a password against its stored form in constant time.
func Verify(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" || parts[2] == "" || parts[3] == "" {
		return false
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	var rounds int
	if _, err := fmt.Sscanf(parts[1], "%d", &rounds); err != nil || rounds < 1 || rounds > 10_000_000 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, rounds, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummy is verified for accounts that have no password, so that a wrong
// email costs an attacker the same time as a wrong password.
var dummy = func() string {
	h, _ := Hash("a password no account will ever have")
	return h
}()

// Provider implements auth.LoginProvider.
type Provider struct {
	Store       store.Store
	MaxFailures int           // default 5
	LockFor     time.Duration // default 15m
	Now         func() time.Time
}

func (p *Provider) Name() string         { return issuer }
func (p *Provider) CallbackPath() string { return "/login/" + issuer }

// FormLogin tells the web layer to require the CSRF token on the callback.
func (p *Provider) FormLogin() bool { return true }

func (p *Provider) now() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func (p *Provider) maxFailures() int {
	if p.MaxFailures > 0 {
		return p.MaxFailures
	}
	return defaultMaxFailures
}

func (p *Provider) lockFor() time.Duration {
	if p.LockFor > 0 {
		return p.LockFor
	}
	return defaultLockFor
}

// ---- login page ----

type loginPage struct {
	Action string
	Next   string
	CSRF   string
}

// The page is one file: inline CSS is allowed by the CSP, nothing is fetched.
var loginTemplate = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Вход — AIFolio</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#f4f5f7;font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;color:#1f2933}
main{width:100%;max-width:22rem;padding:2rem;background:#fff;border-radius:8px;box-shadow:0 1px 3px rgba(0,0,0,.12)}
h1{margin:0 0 1.25rem;font-size:1.375rem}
label{display:block;margin-bottom:.25rem;font-size:.875rem;font-weight:600}
input{display:block;width:100%;box-sizing:border-box;margin-bottom:1rem;padding:.5rem .625rem;border:1px solid #c5ccd3;border-radius:4px;font-size:1rem}
input:focus{outline:2px solid #2563eb;outline-offset:1px}
button{width:100%;padding:.625rem;border:0;border-radius:4px;background:#1d4ed8;color:#fff;font-size:1rem;font-weight:600;cursor:pointer}
button:hover{background:#1e40af}
</style>
</head>
<body>
<main>
<h1>Вход</h1>
<form method="post" action="{{.Action}}">
<label for="email">Email</label>
<input id="email" name="email" type="email" autocomplete="username" required autofocus>
<label for="password">Пароль</label>
<input id="password" name="password" type="password" autocomplete="current-password" required>
<input type="hidden" name="next" value="{{.Next}}">
<input type="hidden" name="_csrf" value="{{.CSRF}}">
<button type="submit">Войти</button>
</form>
</main>
</body>
</html>`))

// Begin renders the login form with the CSRF token the web layer hands over.
func (p *Provider) Begin(w http.ResponseWriter, r *http.Request, next string) error {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	return loginTemplate.Execute(w, loginPage{Action: p.CallbackPath(), Next: safeNext(next), CSRF: r.Header.Get("X-CSRF-Token")})
}

// Finish completes the login. Whatever goes wrong, the caller gets
// ErrLoginFailed; the reason goes to the log, never the password.
func (p *Provider) Finish(w http.ResponseWriter, r *http.Request) (*auth.Identity, string, error) {
	// Only the body may carry credentials: they never belong in a URL.
	if err := r.ParseForm(); err != nil {
		return nil, "", ErrLoginFailed
	}
	email := domain.NormalizeEmail(r.PostFormValue("email"))
	password := r.PostFormValue("password")
	next := safeNext(r.FormValue("next"))
	if email == "" || password == "" || len(password) > MaxLen {
		slog.DebugContext(r.Context(), "password: login form rejected", "reason", "malformed input")
		return nil, "", ErrLoginFailed
	}
	now := p.now()
	var identity *auth.Identity
	var refused error
	// A refusal is an outcome, not a failure of the transaction: the failure
	// count it produces must be committed, or no account would ever lock.
	err := p.Store.InTx(r.Context(), func(ctx context.Context, q *store.Q) error {
		user, err := q.UserByEmail(ctx, email)
		if err != nil {
			Verify(dummy, password)
			refused = ErrLoginFailed
			return nil
		}
		hash, _, lockedUntil, err := q.UserPassword(ctx, user.ID)
		if err != nil || hash == "" {
			Verify(dummy, password)
			refused = ErrLoginFailed
			return nil
		}
		ok := Verify(hash, password)
		switch {
		case lockedUntil.After(now):
			slog.DebugContext(ctx, "password: login refused", "reason", "account locked")
			refused = ErrLoginFailed
		case !ok:
			if _, err := q.UserPasswordFailed(ctx, user.ID, p.maxFailures(), p.lockFor(), now); err != nil {
				return err
			}
			slog.DebugContext(ctx, "password: login refused", "reason", "wrong password")
			refused = ErrLoginFailed
		default:
			if err := q.UserPasswordSucceeded(ctx, user.ID, now); err != nil {
				return err
			}
			identity = &auth.Identity{Issuer: issuer, Subject: user.ID, Email: user.Email, Via: issuer}
		}
		return nil
	})
	if err != nil || refused != nil {
		return nil, "", ErrLoginFailed
	}
	return identity, next, nil
}

var _ auth.FormLogin = (*Provider)(nil)

// safeNext keeps the return path on this site.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return "/dashboard"
	}
	return next
}
