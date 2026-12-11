// Package oidc connects the service to an OpenID Connect provider such as
// Keycloak on two fronts: a bearer-token verifier that lets the MCP API act
// as an OAuth 2.0 resource server, and a dashboard login built on the
// authorization code flow with PKCE.
//
// Both halves share one configuration, one discovery document and one rule for
// turning token claims into an auth.Identity.
package oidc

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Config is the provider settings shared by the verifier and the login flow.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       []string
	// RoleClaim names the claim holding role or group names as a string or an
	// array of strings. Keycloak's nested realm_access.roles and
	// resource_access.<azp>.roles are always understood as well.
	RoleClaim string
	// Audience is the resource identifier (the MCP URL) a bearer token must
	// name in its aud. Empty means ClientID.
	Audience string
	// PublicBaseURL is the origin the browser uses to reach the service.
	PublicBaseURL string
	// RedirectPath is the callback path; defaults to /login/oidc/callback.
	RedirectPath string
}

// ResolveFunc binds a verified external identity to a principal. clientID is
// the OAuth client the token was issued for (azp, else client_id, else "").
type ResolveFunc func(ctx context.Context, id *auth.Identity, clientID string) (*auth.Principal, error)

// DefaultRedirectPath is the callback location when Config.RedirectPath is empty.
const DefaultRedirectPath = "/login/oidc/callback"

const (
	// StateCookie carries the signed login state between Begin and Finish.
	StateCookie = "aifolio_oidc_state"
	// stateTTL bounds the whole login round trip.
	stateTTL = 10 * time.Minute
	// httpTimeout bounds each call to the IdP.
	httpTimeout = 10 * time.Second
	// minStateSecret matches AUTH_SESSION_SECRET's minimum length.
	minStateSecret = 32
	// maxNextLen keeps the return path from inflating the state cookie.
	maxNextLen = 1024
	// fallbackNext is used when the requested return path is not site-relative.
	fallbackNext  = "/dashboard"
	cookieVersion = "v1"
)

// signingAlgs are the asymmetric JWS algorithms accepted from any provider.
// HMAC and "none" are deliberately absent: the IdP holds the private key.
var signingAlgs = []string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA"}

// Verifier validates bearer JWTs (access or ID tokens) issued by the IdP and
// implements auth.TokenVerifier.
type Verifier struct {
	cfg      Config
	verifier *oidc.IDTokenVerifier
	resolve  ResolveFunc
}

// discover loads {issuer}/.well-known/openid-configuration so a broken IdP
// setup surfaces at startup rather than on the first login.
func discover(ctx context.Context, issuer string) (*oidc.Provider, error) {
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, httpClient()), issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery for %s: %w", issuer, err)
	}
	return p, nil
}

func httpClient() *http.Client {
	// A fresh client per use: nothing in this package is shared mutable state.
	return &http.Client{Timeout: httpTimeout}
}

// NewVerifier builds the resource-server half. resolve maps the verified
// identity to a principal and may reject it.
func NewVerifier(ctx context.Context, cfg Config, resolve ResolveFunc) (*Verifier, error) {
	if cfg.Issuer == "" {
		return nil, errors.New("oidc: Issuer is required")
	}
	aud := cfg.Audience
	if aud == "" {
		aud = cfg.ClientID
	}
	if aud == "" {
		return nil, errors.New("oidc: Audience or ClientID is required")
	}
	if resolve == nil {
		return nil, errors.New("oidc: resolve is required")
	}
	provider, err := discover(ctx, cfg.Issuer)
	if err != nil {
		return nil, err
	}
	clientCtx := oidc.ClientContext(context.Background(), httpClient())
	return &Verifier{
		cfg:      cfg,
		verifier: provider.VerifierContext(clientCtx, &oidc.Config{ClientID: aud, SupportedSigningAlgs: signingAlgs}),
		resolve:  resolve,
	}, nil
}

// Verify validates the token's signature, issuer, expiry and audience, then
// asks resolve for the principal. Token problems yield auth.ErrUnauthorized
// without detail; resolve errors are wrapped so outages stay distinguishable
// from bad credentials.
func (v *Verifier) Verify(ctx context.Context, token string) (*auth.Principal, error) {
	if token == "" {
		return nil, auth.ErrUnauthorized
	}
	idToken, err := v.verifier.Verify(ctx, token)
	if err != nil {
		// Debug: every personal token reaching a verifier chain lands here.
		slog.DebugContext(ctx, "oidc: bearer token rejected", "reason", err.Error())
		return nil, auth.ErrUnauthorized
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		slog.DebugContext(ctx, "oidc: bearer token claims unreadable", "reason", err.Error())
		return nil, auth.ErrUnauthorized
	}
	p, err := v.resolve(ctx, identity(claims, v.cfg), clientID(claims))
	if err != nil {
		return nil, fmt.Errorf("oidc: resolving principal: %w", err)
	}
	if p == nil {
		return nil, errors.New("oidc: resolving principal: resolver returned none")
	}
	return p, nil
}

// Provider is the dashboard login: authorization code + PKCE. All state lives
// in one signed cookie, so any replica may finish a login another started.
type Provider struct {
	cfg      Config
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	client   *http.Client
	stateKey []byte
	secure   bool // cookies carry Secure for an https PublicBaseURL
	now      func() time.Time
}

// NewProvider prepares the login flow. stateSecret signs the state cookie;
// the signing key is derived from it and the issuer URL, so a cookie issued
// for one IdP is worthless for another.
func NewProvider(ctx context.Context, cfg Config, stateSecret string, now func() time.Time) (*Provider, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" {
		return nil, errors.New("oidc: Issuer and ClientID are required")
	}
	if len(stateSecret) < minStateSecret {
		return nil, fmt.Errorf("oidc: state secret must be at least %d characters", minStateSecret)
	}
	if cfg.RedirectPath == "" {
		cfg.RedirectPath = DefaultRedirectPath
	}
	if !strings.HasPrefix(cfg.RedirectPath, "/") || strings.HasPrefix(cfg.RedirectPath, "//") {
		return nil, fmt.Errorf("oidc: RedirectPath %q must be a site-absolute path", cfg.RedirectPath)
	}
	base, err := url.Parse(cfg.PublicBaseURL)
	if err != nil || base.Scheme != "http" && base.Scheme != "https" || base.Host == "" {
		return nil, fmt.Errorf("oidc: PublicBaseURL %q must be an absolute http(s) URL", cfg.PublicBaseURL)
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "email", "profile"}
	} else if !slices.Contains(cfg.Scopes, "openid") {
		// Without the openid scope the IdP returns no ID token.
		cfg.Scopes = append([]string{"openid"}, cfg.Scopes...)
	}
	if now == nil {
		now = time.Now
	}
	provider, err := discover(ctx, cfg.Issuer)
	if err != nil {
		return nil, err
	}
	client := httpClient()
	return &Provider{
		cfg: cfg,
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     provider.Endpoint(),
			RedirectURL:  strings.TrimRight(cfg.PublicBaseURL, "/") + cfg.RedirectPath,
			Scopes:       cfg.Scopes,
		},
		verifier: provider.VerifierContext(oidc.ClientContext(context.Background(), client), &oidc.Config{
			ClientID:             cfg.ClientID,
			SupportedSigningAlgs: signingAlgs,
			Now:                  now,
		}),
		client:   client,
		stateKey: stateSigningKey(stateSecret, cfg.Issuer),
		secure:   base.Scheme == "https",
		now:      now,
	}, nil
}

func stateSigningKey(secret, issuer string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("aifolio/oidc-state/v1\x00" + issuer))
	return mac.Sum(nil)
}

func (p *Provider) Name() string         { return "oidc" }
func (p *Provider) CallbackPath() string { return p.cfg.RedirectPath }

// loginState is the cookie payload: everything Finish needs to continue.
type loginState struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Next     string `json:"n"`
	Expires  int64  `json:"e"`
}

func (p *Provider) seal(s loginState) (string, error) {
	payload, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, p.stateKey)
	mac.Write([]byte(cookieVersion))
	mac.Write([]byte{0})
	mac.Write(payload)
	return cookieVersion + "." + base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

var errBadState = errors.New("state cookie missing, tampered or expired")

func (p *Provider) open(value string) (loginState, error) {
	var s loginState
	if !strings.HasPrefix(value, cookieVersion+".") {
		return s, errBadState
	}
	body, sig, ok := strings.Cut(strings.TrimPrefix(value, cookieVersion+"."), ".")
	if !ok {
		return s, errBadState
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return s, errBadState
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return s, errBadState
	}
	mac := hmac.New(sha256.New, p.stateKey)
	mac.Write([]byte(cookieVersion))
	mac.Write([]byte{0})
	mac.Write(payload)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return s, errBadState
	}
	if err := json.Unmarshal(payload, &s); err != nil {
		return s, errBadState
	}
	if s.State == "" || s.Verifier == "" || s.Expires <= p.now().Unix() {
		return s, errBadState
	}
	return s, nil
}

func random(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("oidc: randomness unavailable: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Begin starts the flow: it stores state and PKCE verifier in the signed
// cookie and redirects to the IdP. next is sanitised before it is stored.
func (p *Provider) Begin(w http.ResponseWriter, r *http.Request, next string) error {
	state, err := random(32)
	if err != nil {
		return err
	}
	verifier, err := random(32)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	expires := p.now().Add(stateTTL)
	value, err := p.seal(loginState{
		State:    state,
		Verifier: verifier,
		Next:     safeNext(next),
		Expires:  expires.Unix(),
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     StateCookie,
		Value:    value,
		Path:     p.cfg.RedirectPath,
		Expires:  expires,
		MaxAge:   int(stateTTL / time.Second),
		HttpOnly: true,
		Secure:   p.secure,
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	authURL := p.oauth.AuthCodeURL(state,
		oauth2.SetAuthURLParam("code_challenge", challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	)
	// Lax is enough for the callback (a top-level GET) and blocks the cookie
	// on cross-site subrequests.
	http.Redirect(w, r, authURL, http.StatusSeeOther)
	return nil
}

func (p *Provider) clearState(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     StateCookie,
		Value:    "",
		Path:     p.cfg.RedirectPath,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   p.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// Finish completes the flow: it checks the signed state against the state the
// IdP echoed back, exchanges the code with PKCE, verifies the ID token and
// clears the cookie. Every failure is auth.ErrUnauthorized; the reason goes
// to the log only.
func (p *Provider) Finish(w http.ResponseWriter, r *http.Request) (*auth.Identity, string, error) {
	cookie, cookieErr := r.Cookie(StateCookie)
	// Always clear: a failed or finished login must not leave state behind.
	p.clearState(w)
	if cookieErr != nil {
		return nil, "", p.reject(r.Context(), "no state cookie")
	}
	state, err := p.open(cookie.Value)
	if err != nil {
		return nil, "", p.reject(r.Context(), err.Error())
	}
	if echoed := r.FormValue("state"); echoed == "" || !hmac.Equal([]byte(state.State), []byte(echoed)) {
		return nil, "", p.reject(r.Context(), "state mismatch")
	}
	if e := r.FormValue("error"); e != "" {
		return nil, "", p.reject(r.Context(), "provider returned "+e)
	}
	ctx := oidc.ClientContext(r.Context(), p.client)
	tok, err := p.oauth.Exchange(ctx, r.FormValue("code"), oauth2.SetAuthURLParam("code_verifier", state.Verifier))
	if err != nil {
		// The token endpoint's answer names the grant, never a credential.
		slog.WarnContext(r.Context(), "oidc: code exchange failed", "err", err.Error())
		return nil, "", auth.ErrUnauthorized
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, "", p.reject(r.Context(), "token response has no id_token")
	}
	idToken, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, "", p.reject(r.Context(), "id token rejected: "+err.Error())
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return nil, "", p.reject(r.Context(), "id token claims unreadable")
	}
	// aud is checked above; azp, when present, must also name this client.
	if azp, _ := claims["azp"].(string); azp != "" && azp != p.cfg.ClientID {
		return nil, "", p.reject(r.Context(), "id token issued to another client")
	}
	return identity(claims, p.cfg), state.Next, nil
}

func (p *Provider) reject(ctx context.Context, reason string) error {
	slog.DebugContext(ctx, "oidc: login rejected", "reason", reason)
	return auth.ErrUnauthorized
}

// ---- claims ----

// identity projects verified claims onto auth.Identity. issuer is the
// configured one, so identities stay stable across both auth surfaces.
func identity(claims map[string]any, cfg Config) *auth.Identity {
	id := &auth.Identity{Issuer: cfg.Issuer, Via: "oidc"}
	id.Subject, _ = claims["sub"].(string)
	id.Name = firstString(claimPath(claims, "name"), claimPath(claims, "preferred_username"))
	if emailVerified(claims["email_verified"]) {
		id.Email, _ = claims["email"].(string)
	}
	id.Roles = rolesFromClaims(claims, cfg.RoleClaim, clientID(claims))
	return id
}

// clientID is the OAuth client behind a token: azp, else client_id, else "".
func clientID(claims map[string]any) string {
	return firstString(claims["azp"], claims["client_id"])
}

func firstString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// emailVerified trusts only an explicit true; absent or false means the
// address is unverified and must not be used to identify anyone.
func emailVerified(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true")
	}
	return false
}

// rolesFromClaims merges cfg.RoleClaim (string or []string) with Keycloak's
// realm_access.roles and resource_access.<clientID>.roles, in that order.
func rolesFromClaims(claims map[string]any, roleClaim, clientID string) []domain.Role {
	var roles []domain.Role
	addRole := func(s string) {
		if r := domain.Role(strings.TrimSpace(s)); r != "" && !slices.Contains(roles, r) {
			roles = append(roles, r)
		}
	}
	add := func(v any) {
		switch x := v.(type) {
		case string:
			addRole(x)
		case []string:
			for _, s := range x {
				addRole(s)
			}
		case []any:
			for _, item := range x {
				if s, ok := item.(string); ok {
					addRole(s)
				}
			}
		}
	}
	if roleClaim != "" {
		add(claimPath(claims, roleClaim))
	}
	add(claimPath(claims, "realm_access.roles"))
	if clientID != "" {
		add(claimPath(claims, "resource_access."+clientID+".roles"))
	}
	return roles
}

// claimPath walks nested objects along a dotted path. Each segment is matched
// longest-first so keys that themselves contain dots (client ids) still work.
func claimPath(claims map[string]any, path string) any {
	for i := len(path); i > 0; i-- {
		if v, ok := claims[path[:i]]; ok {
			if i == len(path) {
				return v
			}
			if path[i] != '.' {
				continue
			}
			if next, ok := v.(map[string]any); ok {
				return claimPath(next, path[i+1:])
			}
			return nil
		}
	}
	return nil
}

// safeNext keeps a site-relative return path and replaces anything else.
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
