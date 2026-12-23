package oidc

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
)

const (
	testClientID     = "aifolio"
	testClientSecret = "not-a-real-secret"
	testAudience     = "https://mcp.example.org/mcp"
	testStateSecret  = "0123456789abcdef0123456789abcdef"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.Run()
}

// ---- fake OpenID Connect provider ----

type issuedCode struct {
	challenge, redirectURI string
	used                   bool
}

// fakeIDP serves discovery, JWKS, authorize and token endpoints and signs
// ID tokens with a fresh RSA key. codes are single use like at a real IdP.
type fakeIDP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	mu     sync.Mutex
	codes  map[string]*issuedCode
	claims map[string]any
	// tokenErr makes the token endpoint answer this OAuth error.
	tokenErr string
}

func newFakeIDP(t *testing.T) *fakeIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIDP{key: key, codes: map[string]*issuedCode{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.srv.URL,
			"authorization_endpoint":                f.srv.URL + "/authorize",
			"token_endpoint":                        f.srv.URL + "/token",
			"jwks_uri":                              f.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported":              []string{"code"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		pub := f.key.Public().(*rsa.PublicKey)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "test",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}),
		}}})
	})
	mux.HandleFunc("/authorize", f.authorize)
	mux.HandleFunc("/token", f.token)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.claims = f.goodClaims()
	return f
}

// goodClaims is an ID token the service is configured to accept.
func (f *fakeIDP) goodClaims() map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": f.srv.URL, "sub": "user-1", "aud": []any{testClientID}, "azp": testClientID,
		"exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
		"email": "alice@example.org", "email_verified": true, "name": "Alice Example",
		"groups": []any{"editors"},
	}
}

func (f *fakeIDP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for what, want := range map[string]string{
		"client_id": testClientID, "response_type": "code", "code_challenge_method": "S256",
		"code_challenge": "+", "state": "+", "redirect_uri": "+",
	} {
		if want != "+" && q.Get(what) != want || want == "+" && q.Get(what) == "" {
			http.Error(w, "bad "+what, http.StatusBadRequest)
			return
		}
	}
	if !strings.Contains(q.Get("scope"), "openid") {
		http.Error(w, "openid scope required", http.StatusBadRequest)
		return
	}
	code := rand.Text()
	f.mu.Lock()
	f.codes[code] = &issuedCode{challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri")}
	f.mu.Unlock()
	callback, _ := url.Parse(q.Get("redirect_uri"))
	cq := callback.Query()
	cq.Set("code", code)
	cq.Set("state", q.Get("state"))
	cq.Set("iss", f.srv.URL)
	callback.RawQuery = cq.Encode()
	http.Redirect(w, r, callback.String(), http.StatusFound)
}

func (f *fakeIDP) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form", http.StatusBadRequest)
		return
	}
	form := r.PostForm
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = form.Get("client_id"), form.Get("client_secret")
	}
	w.Header().Set("Content-Type", "application/json")
	fail := func(code, desc string) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": desc})
	}
	if id != testClientID || secret != testClientSecret {
		fail("invalid_client", "unknown client")
		return
	}
	if f.tokenErr != "" {
		fail(f.tokenErr, "configured failure")
		return
	}
	if form.Get("grant_type") != "authorization_code" {
		fail("unsupported_grant_type", "")
		return
	}
	f.mu.Lock()
	c := f.codes[form.Get("code")]
	fresh := c != nil && !c.used
	if fresh {
		c.used = true
	}
	claims := maps.Clone(f.claims)
	f.mu.Unlock()
	if !fresh || form.Get("redirect_uri") != c.redirectURI {
		fail("invalid_grant", "code not valid")
		return
	}
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
		fail("invalid_grant", "pkce mismatch")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 3600, "id_token": f.sign(claims),
	})
}

func (f *fakeIDP) sign(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT","kid":"test"}`))
	payload, _ := json.Marshal(claims)
	signingInput := header + "." + base64.RawURLEncoding.EncodeToString(payload)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// ---- service-side harness ----

type outcome struct {
	id   *auth.Identity
	next string
	err  error
}

// newService mimics the web layer around a LoginProvider listening on a
// fresh port; publicURL must be the base URL the provider was built with.
func newService(t *testing.T, lis net.Listener, publicURL string, p *Provider) (*httptest.Server, <-chan outcome) {
	t.Helper()
	if publicURL != "http://"+lis.Addr().String() {
		t.Fatalf("publicURL %q does not match listener %s", publicURL, lis.Addr())
	}
	results := make(chan outcome, 8)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if err := p.Begin(w, r, r.URL.Query().Get("next")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("GET "+p.CallbackPath(), func(w http.ResponseWriter, r *http.Request) {
		id, next, err := p.Finish(w, r)
		results <- outcome{id, next, err}
		if err != nil {
			http.Error(w, "login failed", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "page "+r.URL.Path)
	})
	svc := httptest.NewUnstartedServer(mux)
	svc.Listener = lis
	svc.Start()
	t.Cleanup(svc.Close)
	return svc, results
}

// listen reserves the port the service will be served on; the returned base
// URL feeds the provider before newService binds the same listener.
func listen(t *testing.T) (net.Listener, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return lis, "http://" + lis.Addr().String()
}

func newProvider(t *testing.T, idp *fakeIDP, publicURL, secret string, now func() time.Time) *Provider {
	t.Helper()
	p, err := NewProvider(context.Background(), Config{
		Issuer: idp.srv.URL, ClientID: testClientID, ClientSecret: testClientSecret,
		RoleClaim: "groups", PublicBaseURL: publicURL,
	}, secret, now)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// browser is an HTTP client with a cookie jar that records its route.
type browser struct {
	client    *http.Client
	jar       *cookiejar.Jar
	visited   []string
	responses []*http.Response
}

type recordingTransport struct {
	base http.RoundTripper
	b    *browser
}

func (rt recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := rt.base.RoundTrip(r)
	if err == nil {
		rt.b.visited = append(rt.b.visited, r.URL.String())
		rt.b.responses = append(rt.b.responses, resp)
	}
	return resp, err
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{jar: jar}
	b.client = &http.Client{Jar: jar, Transport: recordingTransport{http.DefaultTransport, b}}
	return b
}

func (b *browser) get(t *testing.T, raw string) (string, *http.Response) {
	t.Helper()
	resp, err := b.client.Get(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body), resp
}

func (b *browser) callbackURL() *url.URL {
	for _, v := range b.visited {
		if u, _ := url.Parse(v); strings.Contains(u.Path, "/callback") {
			return u
		}
	}
	return nil
}

func (b *browser) responseFor(path string) *http.Response {
	for i, v := range b.visited {
		if u, _ := url.Parse(v); u.Path == path {
			return b.responses[i]
		}
	}
	return nil
}

func setCookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// startLogin runs Begin through a recorder and walks the IdP authorize step
// by hand, returning the state cookie and the code/state sent to the callback.
func startLogin(t *testing.T, p *Provider, next string) (*http.Cookie, string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := p.Begin(rec, httptest.NewRequest(http.MethodGet, "/login?next="+url.QueryEscape(next), nil), next); err != nil {
		t.Fatal(err)
	}
	res := rec.Result()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("Begin status = %d, want 303", res.StatusCode)
	}
	cookies := res.Cookies()
	if len(cookies) != 1 || cookies[0].Name != StateCookie {
		t.Fatalf("Begin cookies = %v, want one %s", cookies, StateCookie)
	}
	noredir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer noredir.CloseIdleConnections()
	resp, err := noredir.Get(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want 302", resp.StatusCode)
	}
	cb, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return cookies[0], cb.Query().Get("code"), cb.Query().Get("state")
}

func finish(p *Provider, cookie *http.Cookie, code, state string) (*auth.Identity, string, error, *http.Response) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, p.CallbackPath()+"?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	id, next, err := p.Finish(rec, req)
	return id, next, err, rec.Result()
}

func wantCleared(t *testing.T, res *http.Response) {
	t.Helper()
	c := setCookie(res, StateCookie)
	if c == nil || c.Value != "" || c.MaxAge > 0 {
		t.Fatalf("state cookie not cleared: %+v", c)
	}
}

func TestLoginRoundtrip(t *testing.T) {
	idp := newFakeIDP(t)
	idp.claims["realm_access"] = map[string]any{"roles": []any{"admin", "editors"}}
	idp.claims["resource_access"] = map[string]any{testClientID: map[string]any{"roles": []any{"editor"}}}
	lis, public := listen(t)
	p := newProvider(t, idp, public, testStateSecret, time.Now)
	_, results := newService(t, lis, public, p)
	b := newBrowser(t)

	body, _ := b.get(t, public+"/login?next="+url.QueryEscape("/d/abc/?tab=1"))
	if want := "page /d/abc/"; body != want {
		t.Fatalf("landed on %q, want %q (route %v)", body, want, b.visited)
	}
	got := <-results
	if got.err != nil {
		t.Fatalf("Finish: %v", got.err)
	}
	if got.next != "/d/abc/?tab=1" {
		t.Errorf("next = %q", got.next)
	}
	id := got.id
	if id.Issuer != idp.srv.URL || id.Subject != "user-1" || id.Email != "alice@example.org" ||
		id.Name != "Alice Example" || id.Via != "oidc" {
		t.Errorf("identity = %+v", id)
	}
	if want := []domain.Role{"editors", "admin", "editor"}; !slices.Equal(id.Roles, want) {
		t.Errorf("roles = %v, want %v", id.Roles, want)
	}

	// The authorize request carries PKCE and the registered redirect URI.
	var authURL *url.URL
	for _, v := range b.visited {
		if u, _ := url.Parse(v); u.Path == "/authorize" {
			authURL = u
		}
	}
	if authURL == nil {
		t.Fatalf("route never reached the IdP: %v", b.visited)
	}
	q := authURL.Query()
	if q.Get("client_id") != testClientID || q.Get("response_type") != "code" ||
		q.Get("redirect_uri") != public+"/login/oidc/callback" || !strings.Contains(q.Get("scope"), "openid") {
		t.Errorf("authorize query = %s", q)
	}
	if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || len(q.Get("state")) < 43 {
		t.Errorf("PKCE/state parameters: method=%q challenge=%q state=%q", q.Get("code_challenge_method"), q.Get("code_challenge"), q.Get("state"))
	}
	// The state cookie is scoped to the callback and cleared afterwards.
	ck := setCookie(b.responseFor("/login"), StateCookie)
	if ck == nil || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Secure || ck.MaxAge != 600 || ck.Path != "/login/oidc/callback" {
		t.Errorf("state cookie attributes = %+v", ck)
	}
	if u, _ := url.Parse(public); len(b.jar.Cookies(u)) != 0 {
		t.Errorf("jar still holds %v", b.jar.Cookies(u))
	}
	wantCleared(t, b.responseFor("/login/oidc/callback"))
}

func TestProviderSecureCookieWithHTTPS(t *testing.T) {
	idp := newFakeIDP(t)
	p := newProvider(t, idp, "https://aifolio.example.org", testStateSecret, time.Now)
	cookie, code, state := startLogin(t, p, "/settings")
	if !cookie.Secure {
		t.Errorf("cookie.Secure = false for an https PublicBaseURL")
	}
	if _, _, err, _ := finish(p, cookie, code, state); err != nil {
		t.Fatalf("Finish: %v", err)
	}
}

func TestBeginSanitisesNext(t *testing.T) {
	for _, tc := range []struct{ next, want string }{
		{"", "/dashboard"}, {"/ok/path?x=1#f", "/ok/path?x=1#f"},
		{"https://evil.example/", "/dashboard"}, {"//evil.example/", "/dashboard"},
		{"/\\evil.example/", "/dashboard"}, {"/\t/evil.example/", "/dashboard"},
		{"/" + strings.Repeat("a", maxNextLen+1), "/dashboard"},
	} {
		idp := newFakeIDP(t)
		p := newProvider(t, idp, "https://aifolio.example.org", testStateSecret, time.Now)
		cookie, code, state := startLogin(t, p, tc.next)
		stored, err := p.open(cookie.Value)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if stored.Next != tc.want {
			t.Errorf("next %q stored as %q, want %q", tc.next, stored.Next, tc.want)
		}
		_, next, err, _ := finish(p, cookie, code, state)
		if err != nil {
			t.Fatalf("Finish: %v", err)
		}
		if next != tc.want {
			t.Errorf("Finish next = %q, want %q", next, tc.want)
		}
	}
}

func TestFinishRejects(t *testing.T) {
	clock := time.Now()
	tests := []struct {
		name    string
		arrange func(t *testing.T, p *Provider, idp *fakeIDP, cookie **http.Cookie, code, state *string)
		wantLog bool
	}{
		{name: "missing cookie", arrange: func(_ *testing.T, _ *Provider, _ *fakeIDP, c **http.Cookie, _, _ *string) { *c = nil }},
		{name: "tampered state", arrange: func(_ *testing.T, _ *Provider, _ *fakeIDP, _ **http.Cookie, _, s *string) { *s = tamperAt(*s, 0) }},
		{name: "empty state", arrange: func(_ *testing.T, _ *Provider, _ *fakeIDP, _ **http.Cookie, _, s *string) { *s = "" }},
		{name: "tampered cookie", arrange: func(_ *testing.T, _ *Provider, _ *fakeIDP, c **http.Cookie, _, _ *string) {
			(*c).Value = tamperAt((*c).Value, 3)
		}},
		{name: "garbage cookie", arrange: func(_ *testing.T, _ *Provider, _ *fakeIDP, c **http.Cookie, _, _ *string) { (*c).Value = "v1.oops" }},
		{name: "expired state", arrange: func(_ *testing.T, _ *Provider, _ *fakeIDP, _ **http.Cookie, _, _ *string) {
			clock = clock.Add(stateTTL + time.Minute)
		}},
		{name: "code replay", arrange: func(t *testing.T, p *Provider, _ *fakeIDP, c **http.Cookie, code, state *string) {
			if _, _, err, _ := finish(p, *c, *code, *state); err != nil {
				t.Fatalf("first Finish: %v", err)
			}
		}},
		{name: "wrong issuer", arrange: func(_ *testing.T, _ *Provider, idp *fakeIDP, _ **http.Cookie, _, _ *string) {
			idp.claims["iss"] = "https://other.example.org"
		}},
		{name: "wrong audience", arrange: func(_ *testing.T, _ *Provider, idp *fakeIDP, _ **http.Cookie, _, _ *string) {
			idp.claims["aud"] = []any{"other-app"}
		}},
		{name: "expired token", arrange: func(_ *testing.T, _ *Provider, idp *fakeIDP, _ **http.Cookie, _, _ *string) {
			idp.claims["exp"] = time.Now().Add(-time.Hour).Unix()
		}},
		{name: "other authorized party", arrange: func(_ *testing.T, _ *Provider, idp *fakeIDP, _ **http.Cookie, _, _ *string) {
			idp.claims["azp"] = "other-app"
		}},
		{name: "token endpoint failure", arrange: func(_ *testing.T, _ *Provider, idp *fakeIDP, _ **http.Cookie, _, _ *string) {
			idp.tokenErr = "invalid_grant"
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			idp := newFakeIDP(t)
			p := newProvider(t, idp, "https://aifolio.example.org", testStateSecret, func() time.Time { return clock })
			cookie, code, state := startLogin(t, p, "/ok")
			tc.arrange(t, p, idp, &cookie, &code, &state)
			id, next, err, res := finish(p, cookie, code, state)
			if !errors.Is(err, auth.ErrUnauthorized) {
				t.Fatalf("err = %v, want auth.ErrUnauthorized", err)
			}
			if id != nil || next != "" {
				t.Errorf("on failure got identity %+v, next %q", id, next)
			}
			wantCleared(t, res)
		})
	}
}

func TestFinishRejectsCookieFromOtherSecret(t *testing.T) {
	idp := newFakeIDP(t)
	other := newProvider(t, idp, "https://aifolio.example.org", testStateSecret[:31]+"x", time.Now)
	cookie, code, state := startLogin(t, other, "/ok")
	p := newProvider(t, idp, "https://aifolio.example.org", testStateSecret, time.Now)
	if _, _, err, _ := finish(p, cookie, code, state); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("a cookie signed for another secret was accepted: %v", err)
	}
}

func TestFinishRejectsUnverifiedEmailAndUsesFallbackName(t *testing.T) {
	idp := newFakeIDP(t)
	idp.claims["email_verified"] = false
	delete(idp.claims, "name")
	idp.claims["preferred_username"] = "alice"
	p := newProvider(t, idp, "https://aifolio.example.org", testStateSecret, time.Now)
	cookie, code, state := startLogin(t, p, "/ok")
	id, _, err, _ := finish(p, cookie, code, state)
	if err != nil {
		t.Fatal(err)
	}
	if id.Email != "" {
		t.Errorf("unverified email trusted: %q", id.Email)
	}
	if id.Name != "alice" {
		t.Errorf("Name = %q, want alice", id.Name)
	}
}

func TestNewProviderMisconfigured(t *testing.T) {
	idp := newFakeIDP(t)
	good := Config{Issuer: idp.srv.URL, ClientID: testClientID, PublicBaseURL: "https://aifolio.example.org"}
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		secret string
	}{
		{name: "no issuer", mutate: func(c *Config) { c.Issuer = "" }},
		{name: "wrong issuer", mutate: func(c *Config) { c.Issuer = idp.srv.URL + "/other" }},
		{name: "no client", mutate: func(c *Config) { c.ClientID = "" }},
		{name: "relative base url", mutate: func(c *Config) { c.PublicBaseURL = "aifolio.example.org" }},
		{name: "ftp base url", mutate: func(c *Config) { c.PublicBaseURL = "ftp://aifolio.example.org" }},
		{name: "off-site callback", mutate: func(c *Config) { c.RedirectPath = "//evil.example/cb" }},
		{name: "query callback", mutate: func(c *Config) { c.RedirectPath = "cb" }},
		{name: "short secret", mutate: func(*Config) {}, secret: "too-short"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := good
			tc.mutate(&cfg)
			secret := testStateSecret
			if tc.secret != "" {
				secret = tc.secret
			}
			if _, err := NewProvider(context.Background(), cfg, secret, nil); err == nil {
				t.Fatal("NewProvider accepted a broken configuration")
			}
		})
	}
	p := newProvider(t, idp, "https://aifolio.example.org", testStateSecret, nil)
	if p.Name() != "oidc" || p.CallbackPath() != DefaultRedirectPath {
		t.Errorf("Name/CallbackPath = %q/%q", p.Name(), p.CallbackPath())
	}
	if !slices.Equal(p.cfg.Scopes, []string{"openid", "email", "profile"}) {
		t.Errorf("default scopes = %v", p.cfg.Scopes)
	}
}

// ---- verifier (resource server) ----

func TestVerifier(t *testing.T) {
	idp := newFakeIDP(t)
	var gotID *auth.Identity
	var gotClient string
	resolve := func(_ context.Context, id *auth.Identity, clientID string) (*auth.Principal, error) {
		gotID, gotClient = id, clientID
		if id.Subject == "blocked" {
			return nil, auth.ErrUnauthorized
		}
		return &auth.Principal{UserID: "u-" + id.Subject, Kind: auth.KindAgent, ConnectionID: clientID, Via: "oidc"}, nil
	}
	v, err := NewVerifier(context.Background(), Config{
		Issuer: idp.srv.URL, ClientID: testClientID, RoleClaim: "groups", Audience: testAudience,
	}, resolve)
	if err != nil {
		t.Fatal(err)
	}
	var _ auth.TokenVerifier = v

	// Keycloak-style access token: resource audience, azp, nested roles.
	token := idp.sign(map[string]any{
		"iss": idp.srv.URL, "sub": "user-1", "exp": time.Now().Add(time.Hour).Unix(),
		"aud": []any{testAudience, "account"}, "azp": "agent-cli",
		"email": "alice@example.org", "email_verified": true, "name": "Alice Example",
		"groups":          []any{"editors"},
		"realm_access":    map[string]any{"roles": []any{"admin", "editors", "offline_access"}},
		"resource_access": map[string]any{"agent-cli": map[string]any{"roles": []any{"editor"}}, "other": map[string]any{"roles": []any{"nobody"}}},
	})
	p, err := v.Verify(context.Background(), token)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if p.ConnectionID != "agent-cli" || p.UserID != "u-user-1" || gotClient != "agent-cli" {
		t.Errorf("principal = %+v, clientID %q", p, gotClient)
	}
	if want := []domain.Role{"editors", "admin", "offline_access", "editor"}; !slices.Equal(gotID.Roles, want) {
		t.Errorf("roles = %v, want %v", gotID.Roles, want)
	}
	if gotID.Issuer != idp.srv.URL || gotID.Subject != "user-1" || gotID.Email != "alice@example.org" || gotID.Name != "Alice Example" || gotID.Via != "oidc" {
		t.Errorf("identity = %+v", gotID)
	}

	t.Run("client_id claim fallback", func(t *testing.T) {
		tok := idp.sign(map[string]any{"iss": idp.srv.URL, "sub": "svc", "exp": time.Now().Add(time.Hour).Unix(),
			"aud": []any{testAudience}, "client_id": "ci-claim", "email_verified": "true", "email": "x@example.org"})
		if _, err := v.Verify(context.Background(), tok); err != nil {
			t.Fatal(err)
		}
		if gotClient != "ci-claim" || gotID.Email != "x@example.org" {
			t.Errorf("clientID = %q, email %q", gotClient, gotID.Email)
		}
	})

	reject := func(name string, claims map[string]any) {
		t.Run(name, func(t *testing.T) {
			gotID, gotClient = nil, ""
			p, err := v.Verify(context.Background(), idp.sign(claims))
			if !errors.Is(err, auth.ErrUnauthorized) {
				t.Fatalf("err = %v, want auth.ErrUnauthorized", err)
			}
			if err != nil && strings.Contains(err.Error(), "example.org") {
				t.Errorf("error leaks token detail: %v", err)
			}
			if p != nil {
				t.Errorf("principal returned for a bad token: %+v", p)
			}
		})
	}
	base := func() map[string]any {
		return map[string]any{"iss": idp.srv.URL, "sub": "user-1", "exp": time.Now().Add(time.Hour).Unix(), "aud": []any{testAudience}}
	}
	c := base()
	c["aud"] = []any{"other-api", "account"}
	reject("wrong audience", c)
	c = base()
	c["iss"] = "https://other.example.org"
	reject("wrong issuer", c)
	c = base()
	c["exp"] = time.Now().Add(-time.Minute).Unix()
	reject("expired", c)

	// resolve's verdict passes through: wrapped, chain-visible.
	if _, err := v.Verify(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	c = base()
	c["sub"] = "blocked"
	if _, err := v.Verify(context.Background(), idp.sign(c)); !errors.Is(err, auth.ErrUnauthorized) {
		t.Errorf("blocked user: err = %v", err)
	}
	boom := errors.New("database is down")
	v.resolve = func(context.Context, *auth.Identity, string) (*auth.Principal, error) { return nil, boom }
	if _, err := v.Verify(context.Background(), token); !errors.Is(err, boom) || errors.Is(err, auth.ErrUnauthorized) {
		t.Errorf("resolve outage: err = %v, want wrapped boom", err)
	}
	v.resolve = func(context.Context, *auth.Identity, string) (*auth.Principal, error) { return nil, nil }
	if _, err := v.Verify(context.Background(), token); err == nil || errors.Is(err, auth.ErrUnauthorized) {
		t.Errorf("nil principal: err = %v", err)
	}
}

func TestVerifierRejectsRawGarbage(t *testing.T) {
	idp := newFakeIDP(t)
	v, err := NewVerifier(context.Background(), Config{Issuer: idp.srv.URL, Audience: testAudience},
		func(context.Context, *auth.Identity, string) (*auth.Principal, error) { return &auth.Principal{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", "not-a-jwt", "a.b.c", "eyJhbGciOiJIUzI1NiJ9.e30.x"} {
		if p, err := v.Verify(context.Background(), raw); !errors.Is(err, auth.ErrUnauthorized) || p != nil {
			t.Errorf("Verify(%q) = %+v, %v", raw, p, err)
		}
	}
}

func TestNewVerifierMisconfigured(t *testing.T) {
	idp := newFakeIDP(t)
	resolve := func(context.Context, *auth.Identity, string) (*auth.Principal, error) { return &auth.Principal{}, nil }
	for _, tc := range []struct {
		name string
		cfg  Config
	}{
		{"no issuer", Config{Audience: testAudience}},
		{"no audience or client", Config{Issuer: idp.srv.URL}},
		{"unreachable issuer", Config{Issuer: "http://127.0.0.1:1", Audience: testAudience}},
	} {
		if _, err := NewVerifier(context.Background(), tc.cfg, resolve); err == nil {
			t.Errorf("%s: NewVerifier succeeded", tc.name)
		}
	}
	if _, err := NewVerifier(context.Background(), Config{Issuer: idp.srv.URL, Audience: testAudience}, nil); err == nil {
		t.Error("nil resolver accepted")
	}
	// Audience defaults to ClientID.
	v, err := NewVerifier(context.Background(), Config{Issuer: idp.srv.URL, ClientID: testClientID}, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(context.Background(), idp.sign(idp.goodClaims())); err != nil {
		t.Errorf("ID token for ClientID audience rejected: %v", err)
	}
	if _, err := v.Verify(context.Background(), idp.sign(map[string]any{
		"iss": idp.srv.URL, "sub": "u", "exp": time.Now().Add(time.Hour).Unix(), "aud": []any{testAudience},
	})); !errors.Is(err, auth.ErrUnauthorized) {
		t.Errorf("token for another audience accepted: %v", err)
	}
}

func TestRolesFromClaims(t *testing.T) {
	claims := map[string]any{
		"groups":       []any{" b ", "", "admin", "admin"},
		"solo":         "solo-role",
		"mixed":        []any{"one", 2, "one"},
		"realm_access": map[string]any{"roles": []any{"realm"}},
		"resource_access": map[string]any{
			"my.client": map[string]any{"roles": []any{"res", "groups"}},
			"other":     map[string]any{"roles": []any{"nope"}},
		},
	}
	for _, tc := range []struct {
		roleClaim, clientID string
		want                []domain.Role
	}{
		{"groups", "my.client", []domain.Role{"b", "admin", "realm", "res", "groups"}},
		{"solo", "my.client", []domain.Role{"solo-role", "realm", "res", "groups"}},
		{"missing", "my.client", []domain.Role{"realm", "res", "groups"}},
		{"", "", []domain.Role{"realm"}},
		{"mixed", "", []domain.Role{"one", "realm"}},
		{"realm_access.roles", "", []domain.Role{"realm"}},
	} {
		if got := rolesFromClaims(claims, tc.roleClaim, tc.clientID); !slices.Equal(got, tc.want) {
			t.Errorf("rolesFromClaims(%q, %q) = %v, want %v", tc.roleClaim, tc.clientID, got, tc.want)
		}
	}
}

func TestClaimPath(t *testing.T) {
	claims := map[string]any{"a": map[string]any{"b": map[string]any{"c": "deep"}}, "a.b": map[string]any{"c": "flat"}}
	for _, tc := range []struct {
		path string
		want string
	}{
		{"a.b.c", "flat"}, {"a", ""}, {"x.y.z", ""}, {"", ""},
	} {
		got, _ := claimPath(claims, tc.path).(string)
		if got != tc.want {
			t.Errorf("claimPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// tamperAt changes one character of a value for certain: the replacement is
// never the character already there, so the "tampered" value really differs.
// (A fixed replacement was a 1-in-N flake: when the original character was
// already that one, the state or cookie stayed valid.)
func tamperAt(v string, i int) string {
	c := byte('a')
	if v[i] == c {
		c = 'b'
	}
	return v[:i] + string(c) + v[i+1:]
}
