package ldap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	goldap "github.com/go-ldap/ldap/v3"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.Run()
}

func mustProvider(t *testing.T, cfg Config) *Provider {
	t.Helper()
	p, err := NewProvider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var _ auth.LoginProvider = p
	return p
}

func testConfig() Config {
	return Config{URL: "ldap://ldap.example.org", BaseDN: "dc=example,dc=org", UserFilter: "(uid=%s)"}
}

func TestBeginLeadsToLoginPage(t *testing.T) {
	p := mustProvider(t, testConfig())
	for _, tc := range []struct{ name, next, want string }{
		{"defaults", "", "/login?form=ldap&next=%2Fdashboard"},
		{"next", "/a?b=1&c=<d>", "/login?form=ldap&next=%2Fa%3Fb%3D1%26c%3D%3Cd%3E"},
		{"open redirect", "https://evil.example/", "/login?form=ldap&next=%2Fdashboard"},
		{"protocol relative", "//evil.example/", "/login?form=ldap&next=%2Fdashboard"},
		{"backslash", "/\\evil.example/", "/login?form=ldap&next=%2Fdashboard"},
		{"control char", "/\t/evil.example/", "/login?form=ldap&next=%2Fdashboard"},
		{"not a path", "javascript:alert(1)", "/login?form=ldap&next=%2Fdashboard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/login/ldap", nil)
			rec := httptest.NewRecorder()
			if err := p.Begin(rec, req, tc.next); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusSeeOther {
				t.Errorf("status = %d, want 303", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Errorf("Location = %q, want %q", got, tc.want)
			}
		})
	}
}

// The login page draws the directory's own fields: a username, not an email.
func TestLoginForm(t *testing.T) {
	p := mustProvider(t, testConfig())
	f := p.LoginForm("ru")
	if !p.FormLogin() {
		t.Fatal("ldap login must be a form login")
	}
	if len(f.Fields) != 2 || f.Button == "" {
		t.Fatalf("login form = %+v", f)
	}
	user, pw := f.Fields[0], f.Fields[1]
	if user.Name != "username" || user.Type != "text" || user.Label != "Имя пользователя" || !user.Autofocus {
		t.Errorf("username field = %+v", user)
	}
	if pw.Name != "password" || pw.Type != "password" {
		t.Errorf("password field = %+v", pw)
	}
	for _, fd := range f.Fields {
		if fd.Name == "email" || fd.Type == "email" {
			t.Errorf("the LDAP form must not ask for an email: %+v", fd)
		}
	}
}

func TestFinishRejectsMalformedInput(t *testing.T) {
	p := mustProvider(t, Config{URL: "ldap://127.0.0.1:1", BaseDN: "dc=example,dc=org", UserFilter: "(uid=%s)"})
	long := strings.Repeat("a", maxPassword+1)
	for _, tc := range []struct{ name, username, password, inQuery string }{
		{"empty username", "", "pw", ""},
		{"empty password", "alice", "", ""},
		{"password too long", "alice", long, ""},
		{"control character", "al\x00ice", "pw", ""},
		{"tab", "al\tice", "pw", ""},
		{"newline", "al\nice", "pw", ""},
		{"leading space", " alice", "pw", ""},
		{"trailing space", "alice ", "pw", ""},
		{"too long", strings.Repeat("a", maxUsername+1), "pw", ""},
		{"credentials in query only", "", "", "username=alice&password=pw"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"username": {tc.username}, "password": {tc.password}, "next": {"/ok"}}
			target := "/login/ldap"
			if tc.inQuery != "" {
				target += "?" + tc.inQuery
			}
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			id, next, err := p.Finish(httptest.NewRecorder(), req)
			if !errors.Is(err, ErrLoginFailed) || id != nil || next != "" {
				t.Fatalf("Finish = %+v, %q, %v", id, next, err)
			}
			if domain.HTTPStatus(err) != http.StatusUnauthorized {
				t.Errorf("status = %d", domain.HTTPStatus(err))
			}
		})
	}
	if !validUsername("alice") || !validUsername(strings.Repeat("a", maxUsername)) || !validUsername("алёна") {
		t.Error("validUsername rejected legitimate names")
	}
}

func TestFinishDirectoryFailuresAreGeneric(t *testing.T) {
	p := mustProvider(t, Config{URL: "ldap://127.0.0.1:1", BaseDN: "dc=example,dc=org", UserFilter: "(uid=%s)"})
	post := func(ctx context.Context) (*auth.Identity, string, error) {
		form := url.Values{"username": {"alice"}, "password": {"secret-pw"}, "next": {"/ok"}}
		req := httptest.NewRequest(http.MethodPost, "/login/ldap", strings.NewReader(form.Encode())).WithContext(ctx)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		id, next, err := p.Finish(httptest.NewRecorder(), req)
		return id, next, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id, next, err := post(ctx)
	if !errors.Is(err, ErrLoginFailed) || id != nil || next != "" {
		t.Fatalf("unreachable server: Finish = %+v, %q, %v", id, next, err)
	}
	// The caller can tell a user's mistake from an outage only through this
	// one message: it names neither the server nor the credentials.
	for _, leak := range []string{"127.0.0.1", "refused", "secret-pw", "alice"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error leaks %q: %v", leak, err)
		}
	}
	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, _, err := post(cancelled); !errors.Is(err, ErrLoginFailed) {
		t.Errorf("cancelled context: err = %v", err)
	}
}

func TestFiltersEscapeInput(t *testing.T) {
	for _, tc := range []struct{ pattern, in, want string }{
		{"(uid=%s)", "alice", "(uid=alice)"},
		{"(uid=%s)", "*)(uid=*))(|(uid=*", "(uid=\\2a\\29\\28uid=\\2a\\29\\29\\28|\\28uid=\\2a)"},
		{"(member=%s)", "cn=a(b)*\\c,dc=x", "(member=cn=a\\28b\\29\\2a\\5cc,dc=x)"},
	} {
		if got := filter(tc.pattern, tc.in); got != tc.want {
			t.Errorf("filter(%q, %q) = %q, want %q", tc.pattern, tc.in, got, tc.want)
		}
	}
	if got := filter("(uid=%s)", "a\x00b"); got != "(uid=a\\00b)" {
		t.Errorf("NUL not escaped: %q", got)
	}
}

func TestRolesForGroups(t *testing.T) {
	index, err := roleIndex(map[string]string{
		"cn=AIFolio Admins,ou=groups,dc=example,dc=org": string(domain.RoleAdmin),
		"editors":    "editor",
		"CN=Viewers": "viewer",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		groups []string
		want   []domain.Role
	}{
		{"full DN any case or spacing", []string{"CN=aifolio admins, OU=Groups, DC=example, DC=org"}, []domain.Role{domain.RoleAdmin}},
		{"CN only", []string{"cn=AIFOLIO ADMINS,ou=other,dc=x"}, []domain.Role{domain.RoleAdmin}},
		{"bare names", []string{"Editors", "cn=unknown,ou=groups"}, []domain.Role{"editor"}},
		{"several in order without duplicates", []string{"cn=editors,ou=g", "cn=viewers,ou=g", "editors", "nope"}, []domain.Role{"editor", "viewer"}},
		{"nothing matches", []string{"cn=people,ou=g"}, nil},
		{"empty", nil, nil},
	} {
		if got := rolesForGroups(tc.groups, index); !slices.Equal(got, tc.want) {
			t.Errorf("%s: rolesForGroups(%v) = %v, want %v", tc.name, tc.groups, got, tc.want)
		}
	}
	if got := rolesForGroups([]string{"editors"}, nil); got != nil {
		t.Errorf("no RoleGroups configured, got %v", got)
	}
	if _, err := roleIndex(map[string]string{"Admins": "a", "admins": "b"}); err == nil {
		t.Error("colliding keys accepted")
	}
	if _, err := roleIndex(map[string]string{"cn=x, ou=a": "r", "CN=X,OU=A": "r"}); err != nil {
		t.Errorf("same role under two spellings rejected: %v", err)
	}
}

func TestIdentityFromEntry(t *testing.T) {
	p := mustProvider(t, testConfig())
	p.roleGroups, _ = roleIndex(map[string]string{"admins": "admin"})
	entry := goldap.NewEntry("uid=alice,ou=people,dc=example,dc=org", map[string][]string{
		"mail": {"Alice@Example.ORG"}, "cn": {"alice"}, "displayName": {"Alice Example"}, "uid": {"alice"},
	})
	id := p.identity(entry, []string{"cn=admins,ou=groups,dc=example,dc=org"})
	want := auth.Identity{
		Issuer: "ldap://ldap.example.org", Subject: "alice", Email: "alice@example.org",
		Name: "Alice Example", Roles: []domain.Role{"admin"}, Via: "ldap",
	}
	if id.Issuer != want.Issuer || id.Subject != want.Subject || id.Email != want.Email || id.Name != want.Name || id.Via != want.Via || !slices.Equal(id.Roles, want.Roles) {
		t.Errorf("identity = %+v, want %+v", *id, want)
	}
	bare := goldap.NewEntry("cn=bob,ou=people,dc=example,dc=org", map[string][]string{
		"displayname": {"Bob"}, // attribute names are case-insensitive
		"cn":          {"bob"},
	})
	id = p.identity(bare, nil)
	if id.Subject != bare.DN || id.Name != "Bob" || id.Email != "" || id.Roles != nil {
		t.Errorf("identity = %+v", *id)
	}
	cn := goldap.NewEntry("cn=carol,ou=people,dc=example,dc=org", map[string][]string{"cn": {"carol"}})
	if id := p.identity(cn, nil); id.Name != "carol" {
		t.Errorf("name falls back to cn, got %q", id.Name)
	}
}

func TestNewProvider(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(*Config)
	}{
		{"empty url", func(c *Config) { c.URL = "" }},
		{"wrong scheme", func(c *Config) { c.URL = "http://ldap.example.org" }},
		{"no host", func(c *Config) { c.URL = "ldaps://" }},
		{"credentials in url", func(c *Config) { c.URL = "ldap://cn=admin:pw@ldap.example.org" }},
		{"no base dn", func(c *Config) { c.BaseDN = "" }},
		{"no user filter", func(c *Config) { c.UserFilter = "" }},
		{"user filter without placeholder", func(c *Config) { c.UserFilter = "(objectClass=*)" }},
		{"user filter with two placeholders", func(c *Config) { c.UserFilter = "(|(uid=%s)(mail=%s))" }},
		{"group base without filter", func(c *Config) { c.GroupBaseDN = "ou=groups,dc=example,dc=org" }},
		{"group filter without placeholder", func(c *Config) { c.GroupBaseDN = "ou=g"; c.GroupFilter = "(objectClass=groupOfNames)" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			tc.mut(&cfg)
			if _, err := NewProvider(cfg); err == nil {
				t.Fatal("NewProvider accepted a broken configuration")
			}
		})
	}
	p := mustProvider(t, testConfig())
	if p.Name() != "ldap" || p.CallbackPath() != "/login/ldap" {
		t.Errorf("Name/CallbackPath = %q/%q", p.Name(), p.CallbackPath())
	}
	if p.issuer != "ldap://ldap.example.org" || p.addr != "ldap.example.org:389" || p.tlsConfig != nil || p.startTLS {
		t.Errorf("plain provider: issuer %q addr %q tls %v starttls %v", p.issuer, p.addr, p.tlsConfig, p.startTLS)
	}
	cfg := testConfig()
	cfg.StartTLS = true
	cfg.InsecureSkipVerify = true
	p = mustProvider(t, cfg)
	if !p.startTLS || p.tlsConfig == nil || !p.tlsConfig.InsecureSkipVerify || p.tlsConfig.ServerName != "ldap.example.org" {
		t.Errorf("starttls provider: %+v starttls %v", p.tlsConfig, p.startTLS)
	}
	cfg = testConfig()
	cfg.URL = "ldaps://ldap.example.org:636"
	p = mustProvider(t, cfg)
	if p.issuer != "ldap://ldap.example.org:636" || p.addr != "ldap.example.org:636" || p.startTLS || p.tlsConfig == nil {
		t.Errorf("ldaps provider: issuer %q addr %q starttls %v", p.issuer, p.addr, p.startTLS)
	}
	cfg = testConfig()
	cfg.URL = "ldaps://ldap.example.org"
	cfg.StartTLS = true
	p = mustProvider(t, cfg)
	if p.startTLS {
		t.Error("StartTLS must not be attempted over ldaps://")
	}
}

func TestSafeNext(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "/dashboard"}, {"/ok?x=1#h", "/ok?x=1#h"}, {"/dashboard", "/dashboard"},
		{"https://evil.example/", "/dashboard"}, {"//evil.example/", "/dashboard"},
		{"/\\evil.example/", "/dashboard"}, {"/\t/evil.example/", "/dashboard"}, {"/\n/x", "/dashboard"},
		{"/\x7f", "/dashboard"}, {"/" + strings.Repeat("a", maxNextLen+1), "/dashboard"},
	} {
		if got := safeNext(tc.in); got != tc.want {
			t.Errorf("safeNext(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
