// Package ldap implements the dashboard login against an LDAP or Active
// Directory server: a self-contained HTML form, a service-account search for
// the user's entry and a simple bind with the user's password.
package ldap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	goldap "github.com/go-ldap/ldap/v3"
)

// Config is the directory connection and mapping settings.
type Config struct {
	URL                string
	BindDN             string
	BindPassword       string
	BaseDN             string
	UserFilter         string
	GroupBaseDN        string
	GroupFilter        string
	StartTLS           bool
	InsecureSkipVerify bool
	// RoleGroups maps a group (full DN or CN) to the role it grants.
	RoleGroups map[string]string
}

const (
	callbackPath = "/login/ldap"
	dialTimeout  = 10 * time.Second
	// opTimeout bounds every LDAP request on a connection.
	opTimeout = 10 * time.Second
	// maxUsername is the length limit in characters.
	maxUsername = 256
	maxPassword = 1024
	// groupLimit bounds the groups one user may collect.
	groupLimit   = 1000
	fallbackNext = "/dashboard"
	maxNextLen   = 1024
)

// ErrLoginFailed is the only error a failed login produces. Callers must not
// surface its cause: whether a user exists is not public.
var ErrLoginFailed = domain.E(domain.KindUnauthorized, "invalid username or password")

// userAttributes are requested for the user's entry.
var userAttributes = []string{"mail", "cn", "displayName", "memberOf", "uid"}

var errNoSuchUser = errors.New("ldap: no unique entry for the user")

// Provider implements auth.LoginProvider.
type Provider struct {
	cfg        Config
	issuer     string
	addr       string
	tlsConfig  *tls.Config // non-nil for ldaps://
	startTLS   bool
	roleGroups map[string]string // every group spelling a config key covers
}

// NewProvider validates the configuration. It does not contact the server.
func NewProvider(cfg Config) (*Provider, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Hostname() == "" || u.Scheme != "ldap" && u.Scheme != "ldaps" || u.User != nil {
		return nil, fmt.Errorf("ldap: URL must be ldap:// or ldaps://host[:port], got %q", cfg.URL)
	}
	if cfg.BaseDN == "" || cfg.UserFilter == "" {
		return nil, errors.New("ldap: BaseDN and UserFilter are required")
	}
	if strings.Count(cfg.UserFilter, "%s") != 1 {
		return nil, fmt.Errorf("ldap: UserFilter must contain exactly one %%s, got %q", cfg.UserFilter)
	}
	if cfg.GroupBaseDN != "" && (cfg.GroupFilter == "" || strings.Count(cfg.GroupFilter, "%s") != 1) {
		return nil, fmt.Errorf("ldap: GroupFilter must contain exactly one %%s when GroupBaseDN is set, got %q", cfg.GroupFilter)
	}
	port := u.Port()
	if port == "" {
		port = "389"
		if u.Scheme == "ldaps" {
			port = "636"
		}
	}
	var tlsConfig *tls.Config
	if cfg.StartTLS || u.Scheme == "ldaps" {
		tlsConfig = &tls.Config{
			ServerName: u.Hostname(),
			MinVersion: tls.VersionTLS12,
			// InsecureSkipVerify is the operator's explicit choice for a
			// self-signed directory certificate on an internal network.
			InsecureSkipVerify: cfg.InsecureSkipVerify,
		}
	}
	roles, err := roleIndex(cfg.RoleGroups)
	if err != nil {
		return nil, err
	}
	return &Provider{
		cfg: cfg,
		// The issuer keeps the ldap:// scheme even for ldaps so switching to
		// TLS does not change anybody's identity.
		issuer:     "ldap://" + u.Host,
		addr:       net.JoinHostPort(u.Hostname(), port),
		tlsConfig:  tlsConfig,
		startTLS:   cfg.StartTLS && u.Scheme == "ldap",
		roleGroups: roles,
	}, nil
}

func (p *Provider) Name() string         { return "ldap" }
func (p *Provider) CallbackPath() string { return callbackPath }
func (p *Provider) FormLogin() bool      { return true }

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
<label for="username">Имя пользователя</label>
<input id="username" name="username" type="text" autocomplete="username" required autofocus>
<label for="password">Пароль</label>
<input id="password" name="password" type="password" autocomplete="current-password" required>
<input type="hidden" name="next" value="{{.Next}}">
<input type="hidden" name="_csrf" value="{{.CSRF}}">
<button type="submit">Войти</button>
</form>
</main>
</body>
</html>`))

// Begin renders the login form. Submitted credentials are ignored here:
// completing a login is Finish's job, so the form can be re-shown on failure.
// The web layer supplies the CSRF token in X-CSRF-Token and checks it on POST.
func (p *Provider) Begin(w http.ResponseWriter, r *http.Request, next string) error {
	csrf := r.FormValue("_csrf")
	if csrf == "" {
		csrf = r.Header.Get("X-CSRF-Token")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	return loginTemplate.Execute(w, loginPage{Action: callbackPath, Next: safeNext(next), CSRF: csrf})
}

// Finish completes a form login. Failures yield ErrLoginFailed and nothing
// else; the reason is logged.
func (p *Provider) Finish(w http.ResponseWriter, r *http.Request) (*auth.Identity, string, error) {
	// Only the body may carry credentials: they never belong in a URL.
	if err := r.ParseForm(); err != nil {
		return nil, "", ErrLoginFailed
	}
	username, password := r.PostFormValue("username"), r.PostFormValue("password")
	next := safeNext(r.FormValue("next"))
	if !validUsername(username) || password == "" || len(password) > maxPassword {
		slog.DebugContext(r.Context(), "ldap: login form rejected", "reason", "malformed input")
		return nil, "", ErrLoginFailed
	}
	id, err := p.login(r.Context(), username, password)
	if err != nil {
		if isCredentialError(err) {
			slog.DebugContext(r.Context(), "ldap: login failed", "reason", err.Error())
		} else {
			slog.WarnContext(r.Context(), "ldap: login failed", "reason", err.Error())
		}
		return nil, "", ErrLoginFailed
	}
	return id, next, nil
}

// validUsername accepts 1..256 printable characters with no padding, so a
// stray space can never turn one account into another.
func validUsername(u string) bool {
	if u == "" || u != strings.TrimSpace(u) || utf8.RuneCountInString(u) > maxUsername {
		return false
	}
	for _, r := range u {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// ---- directory conversation ----

// login runs the whole bind/search/bind sequence for one user.
func (p *Provider) login(ctx context.Context, username, password string) (*auth.Identity, error) {
	conn, err := p.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("ldap: connect: %w", err)
	}
	defer conn.Close()
	// Closing the connection aborts any pending request, which is how the
	// request context reaches the synchronous go-ldap calls.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if p.startTLS {
		if err := conn.StartTLS(p.tlsConfig); err != nil {
			return nil, fmt.Errorf("ldap: starttls: %w", err)
		}
	}
	if p.cfg.BindDN != "" {
		if err := conn.Bind(p.cfg.BindDN, p.cfg.BindPassword); err != nil {
			return nil, fmt.Errorf("ldap: service bind: %w", err)
		}
	}
	entry, err := p.findUser(conn, username)
	if err != nil {
		return nil, err
	}
	// Groups are looked up under the service identity: directories commonly
	// let a user read only their own entry. Nothing is returned unless the
	// bind below proves the password, so no group leaks on a wrong guess.
	groups, err := p.userGroups(conn, entry)
	if err != nil {
		return nil, err
	}
	// The bind as the user's entry is the actual credential check. It comes
	// last because it replaces the connection's identity.
	if err := conn.Bind(entry.DN, password); err != nil {
		return nil, fmt.Errorf("ldap: user bind: %w", err)
	}
	return p.identity(entry, groups), nil
}

// dial opens the connection with the request context; ldaps:// wraps it in TLS.
func (p *Provider) dial(ctx context.Context) (*goldap.Conn, error) {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", p.addr)
	if err != nil {
		return nil, err
	}
	isTLS := p.tlsConfig != nil && !p.startTLS
	if isTLS {
		tc := tls.Client(nc, p.tlsConfig)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = nc.Close()
			return nil, err
		}
		nc = tc
	}
	conn := goldap.NewConn(nc, isTLS)
	conn.Start()
	conn.SetTimeout(opTimeout)
	return conn, nil
}

// filter fills the single %s of a configured filter with an escaped value,
// so a username can never add its own filter terms.
func filter(pattern, value string) string {
	return fmt.Sprintf(pattern, goldap.EscapeFilter(value))
}

// findUser locates the user's entry; exactly one must match.
func (p *Provider) findUser(conn *goldap.Conn, username string) (*goldap.Entry, error) {
	userFilter := filter(p.cfg.UserFilter, username)
	res, err := conn.Search(goldap.NewSearchRequest(
		p.cfg.BaseDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 2, int(opTimeout/time.Second), false,
		userFilter, userAttributes, nil,
	))
	if err != nil {
		return nil, fmt.Errorf("ldap: user search: %w", err)
	}
	if len(res.Entries) != 1 {
		// Zero or several matches are both reported as "no such user":
		// an ambiguous filter must not let somebody pick whose entry to bind.
		return nil, errNoSuchUser
	}
	return res.Entries[0], nil
}

// userGroups collects memberOf plus, when configured, a group search.
func (p *Provider) userGroups(conn *goldap.Conn, entry *goldap.Entry) ([]string, error) {
	groups := entry.GetEqualFoldAttributeValues("memberOf")
	if p.cfg.GroupBaseDN == "" {
		return groups, nil
	}
	groupFilter := filter(p.cfg.GroupFilter, entry.DN)
	res, err := conn.Search(goldap.NewSearchRequest(
		p.cfg.GroupBaseDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, groupLimit, int(opTimeout/time.Second), false,
		groupFilter, []string{"cn"}, nil,
	))
	if err != nil {
		return nil, fmt.Errorf("ldap: group search: %w", err)
	}
	for _, e := range res.Entries {
		if !slices.Contains(groups, e.DN) {
			groups = append(groups, e.DN)
		}
	}
	return groups, nil
}

func (p *Provider) identity(entry *goldap.Entry, groups []string) *auth.Identity {
	get := entry.GetEqualFoldAttributeValue
	id := &auth.Identity{
		Issuer: p.issuer,
		Email:  domain.NormalizeEmail(get("mail")),
		Name:   get("displayName"),
		Roles:  rolesForGroups(groups, p.roleGroups),
		Via:    "ldap",
	}
	if id.Name == "" {
		id.Name = get("cn")
	}
	if id.Subject = get("uid"); id.Subject == "" {
		id.Subject = entry.DN
	}
	return id
}

// ---- groups and roles ----

// roleIndex expands RoleGroups into every spelling a directory may use, so a
// group is matched by its full DN or by its CN, case-insensitively.
func roleIndex(roleGroups map[string]string) (map[string]string, error) {
	if len(roleGroups) == 0 {
		return nil, nil
	}
	index := make(map[string]string, len(roleGroups)*2)
	var conflicts []string
	for group, role := range roleGroups {
		for _, key := range groupKeys(group) {
			if other, ok := index[key]; ok && other != role {
				conflicts = append(conflicts, key)
			}
			index[key] = role
		}
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return nil, fmt.Errorf("ldap: RoleGroups keys collide ignoring case or DN form: %s", strings.Join(conflicts, ", "))
	}
	return index, nil
}

// rolesForGroups maps directory groups to roles in first-seen order.
func rolesForGroups(groups []string, index map[string]string) []domain.Role {
	var roles []domain.Role
	for _, group := range groups {
		for _, key := range groupKeys(group) {
			if role, ok := index[key]; ok {
				if r := domain.Role(role); r != "" && !slices.Contains(roles, r) {
					roles = append(roles, r)
				}
				break
			}
		}
	}
	return roles
}

// groupKeys lists the names a group answers to: the string as given, its
// normalized DN (whitespace and case folded), and each CN value. Bare names
// that are not DNs only yield themselves.
func groupKeys(group string) []string {
	full := strings.ToLower(strings.TrimSpace(group))
	keys := []string{full}
	if full == "" {
		return keys
	}
	if dn, err := goldap.ParseDN(group); err == nil {
		keys = add(keys, strings.ToLower(dn.String()))
		for _, rdn := range dn.RDNs {
			for _, attr := range rdn.Attributes {
				if strings.EqualFold(attr.Type, "cn") {
					keys = add(keys, strings.ToLower(attr.Value))
				}
			}
		}
	}
	return keys
}

func add(keys []string, key string) []string {
	if key != "" && !slices.Contains(keys, key) {
		keys = append(keys, key)
	}
	return keys
}

// isCredentialError tells a user's mistake from a directory outage so the
// log level can differ without the client learning anything.
func isCredentialError(err error) bool {
	if errors.Is(err, errNoSuchUser) {
		return true
	}
	var lerr *goldap.Error
	if errors.As(err, &lerr) {
		switch lerr.ResultCode {
		case goldap.LDAPResultInvalidCredentials, goldap.LDAPResultNoSuchObject, goldap.LDAPResultInsufficientAccessRights:
			return true
		}
	}
	return false
}

// safeNext mirrors the oidc package: only a site-relative path is honoured.
// Browsers strip tabs/newlines and read backslashes as slashes, so both are
// refused: "/\t/evil" and "/\evil" would otherwise leave the site.
func safeNext(next string) string {
	if next == "" {
		return fallbackNext
	}
	if len(next) > maxNextLen || next[0] != '/' || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return fallbackNext
	}
	if strings.IndexFunc(next, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return fallbackNext
	}
	return next
}
