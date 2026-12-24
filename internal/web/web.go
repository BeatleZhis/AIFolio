// Package web serves the public reader and the dashboard.
package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/accounts"
	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/ratelimit"
)

type Deps struct {
	Cfg       *config.Config
	Svc       *artifacts.Service
	Accounts  *accounts.Accounts
	Sessions  *auth.SessionManager
	Providers []auth.LoginProvider
	// DevLoginEmail enables GET /login/dev for that account (loopback only).
	DevLoginEmail string
	// Onboard publishes the welcome document for a user in the given language; idempotent, may be nil.
	Onboard func(ctx context.Context, userID, lang string) error
	// Limit bounds login attempts per client; nil means no limits.
	Limit *ratelimit.Limiter
	// Version is the build's version, shown in the header; "" or "dev" hides it.
	Version string
}

type Web struct {
	d    Deps
	tmpl map[string]*template.Template
}

// New parses the templates.
func New(d Deps) (*Web, error) {
	funcs := template.FuncMap{
		"label": func(id string) string {
			switch id {
			case "oidc":
				return "SSO (OIDC)"
			case "ldap":
				return "LDAP"
			default:
				return id
			}
		},
		"t": Lang.T,
		"short": func(s string) string {
			if len(s) > 8 {
				return s[:8]
			}
			return s
		},
	}
	w := &Web{d: d, tmpl: map[string]*template.Template{}}
	for name, body := range map[string]string{"login": loginTmpl, "list": listTmpl, "detail": detailTmpl, "connections": connectionsTmpl, "created": createdTmpl, "audit": auditTmpl, "error": errorTmpl} {
		t, err := template.New(name).Funcs(funcs).Parse("{{define \"css\"}}" + style + "{{end}}" + withDashboardScript(layout) + body)
		if err != nil {
			return nil, err
		}
		w.tmpl[name] = t
	}
	return w, nil
}

// Register mounts the reader and the dashboard routes.
func (w *Web) Register(mux *http.ServeMux) {
	for _, method := range []string{"GET", "HEAD"} {
		mux.HandleFunc(method+" /d/{id}", w.canonical)
		mux.HandleFunc(method+" /d/{id}/", w.reader)
	}
	// Brand icons: linked by the dashboard and served on the reader host too.
	mux.HandleFunc("GET /favicon.svg", staticAsset(faviconSVG, "image/svg+xml"))
	mux.HandleFunc("GET /favicon.ico", staticAsset(faviconICO, "image/x-icon"))
	mux.HandleFunc("GET /apple-touch-icon.png", staticAsset(appleTouchIcon, "image/png"))
	mux.HandleFunc("GET /", w.home)
	mux.HandleFunc("GET /login", w.login)
	if w.d.DevLoginEmail != "" {
		mux.HandleFunc("GET /login/dev", w.devLogin)
	}
	mux.HandleFunc("POST /logout", w.logout)
	for _, p := range w.d.Providers {
		p := p
		mux.HandleFunc("GET /login/"+p.Name(), func(res http.ResponseWriter, r *http.Request) {
			w.begin(res, r, p)
		})
		mux.HandleFunc("POST "+p.CallbackPath(), func(res http.ResponseWriter, r *http.Request) {
			// A form login posts credentials: a foreign site must not be able
			// to submit them in the user's browser.
			if fl, ok := p.(auth.FormLogin); ok && fl.FormLogin() {
				if err := w.d.Sessions.CheckCSRF(r); err != nil {
					if _, ok := p.(auth.LoginFormProvider); ok {
						w.loginPage(res, r, http.StatusForbidden, DetectLang(r).T("login.csrf_stale"), p.Name())
						return
					}
					w.fail(res, r, err)
					return
				}
			}
			// Credentials are tried here, so this is where guessing is bounded:
			// per address, before the password is checked.
			if w.d.Limit != nil {
				if err := w.d.Limit.Allow(r.Context(), ratelimit.ScopeLogin, ratelimit.Key(nil, w.d.Limit.Client(r))); err != nil {
					res.Header().Set("Retry-After", ratelimit.RetryAfter(err))
					if _, ok := p.(auth.LoginFormProvider); ok {
						w.loginPage(res, r, http.StatusTooManyRequests, DetectLang(r).T("login.rate_limited"), p.Name())
						return
					}
					w.fail(res, r, err)
					return
				}
			}
			w.finish(res, r, p)
		})
		if p.CallbackPath() != "/login/"+p.Name() {
			mux.HandleFunc("GET "+p.CallbackPath(), func(res http.ResponseWriter, r *http.Request) {
				w.finish(res, r, p)
			})
		}
	}
	mux.HandleFunc("GET /dashboard", w.page(w.list))
	mux.HandleFunc("GET /dashboard/artifacts/{id}", w.page(w.detail))
	mux.HandleFunc("GET /dashboard/connections", w.page(w.connections))
	mux.HandleFunc("GET /dashboard/audit", w.page(w.audit))
	mux.HandleFunc("GET /lang", w.setLang)
	mux.HandleFunc("POST /dashboard/connections", w.post(w.createConnection))
	mux.HandleFunc("POST /dashboard/connections/{id}/revoke", w.post(w.revokeConnection))
	mux.HandleFunc("POST /dashboard/artifacts/{id}/delete", w.post(w.delete))
	mux.HandleFunc("POST /dashboard/artifacts/{id}/restore", w.post(w.restore))
	mux.HandleFunc("POST /dashboard/artifacts/{id}/rollback", w.post(w.rollback))
}

// loginForm is one form on the login page: the provider's fields and where
// they are posted.
type loginForm struct {
	auth.LoginForm
	Name   string
	Action string
}

// loginSwitch is the link to another login form on the same page.
type loginSwitch struct {
	Label string
	URL   string
}

// switchLabel names the link that leads to another login form.
type pageData struct {
	DevLogin  bool
	Title     string
	User      *domain.User
	CSRF      string
	BaseURL   string
	Providers []string
	// Form is the login form the page draws now (password or ldap); the other
	// form providers are links that switch to theirs.
	Form        *loginForm
	OtherForms  []loginSwitch
	Next        string
	List        listView
	Flash       string
	Artifact    artifacts.ArtifactInfo
	Artifacts   []artifacts.ArtifactInfo
	Revisions   []artifacts.BuildInfo
	Connections []connectionView
	Audit       auditView
	Version     string
	// Lang is the reader's language; the templates name message keys.
	Lang      Lang
	Token     string
	Label     string
	ExpiresAt string
	Deleted   bool
	Message   string
	// RetainDays is how long a closed link can be restored (retention config).
	RetainDays int
}

type connectionView struct {
	ID         string
	Label      string
	Kind       string
	CreatedAt  string
	ExpiresAt  string
	LastUsedAt string
}

func principalOf(u *domain.User) *auth.Principal {
	return &auth.Principal{UserID: u.ID, Kind: auth.KindHuman, Email: u.Email, Name: u.DisplayName, Roles: u.Roles, Via: "session"}
}

// page guards a dashboard GET with the session and renders with the CSRF token.
func (w *Web) page(fill func(r *http.Request, p *auth.Principal, data *pageData) (string, error)) http.HandlerFunc {
	return func(res http.ResponseWriter, r *http.Request) {
		_, user, err := w.d.Sessions.Load(r)
		if err != nil {
			http.Redirect(res, r, "/login", http.StatusSeeOther)
			return
		}
		retain := w.d.Cfg.Retention.ClosedArtifacts
		if retain <= 0 {
			retain = 30 * 24 * time.Hour
		}
		data := &pageData{User: user, CSRF: w.d.Sessions.EnsureCSRF(res, r), BaseURL: w.d.Cfg.PublicBaseURL, Lang: DetectLang(r),
			RetainDays: int(retain / (24 * time.Hour))}
		name, err := fill(r, principalOf(user), data)
		if err != nil {
			w.fail(res, r, err)
			return
		}
		w.render(res, http.StatusOK, name, data)
	}
}

// post guards a state-changing dashboard request with the session and CSRF.
func (w *Web) post(fn func(r *http.Request, p *auth.Principal) (string, error)) http.HandlerFunc {
	return func(res http.ResponseWriter, r *http.Request) {
		_, user, err := w.d.Sessions.Load(r)
		if err != nil {
			http.Redirect(res, r, "/login", http.StatusSeeOther)
			return
		}
		if err := w.d.Sessions.CheckCSRF(r); err != nil {
			w.fail(res, r, err)
			return
		}
		next, err := fn(r.WithContext(context.WithValue(r.Context(), writerKey{}, res)), principalOf(user))
		if errors.Is(err, errHandled) {
			return
		}
		if err != nil {
			w.fail(res, r, err)
			return
		}
		http.Redirect(res, r, next, http.StatusSeeOther)
	}
}

func (w *Web) render(res http.ResponseWriter, status int, name string, data *pageData) {
	data.Version = versionLabel(w.d.Version)
	w.securityHeaders(res.Header())
	res.Header().Set("Content-Type", "text/html; charset=utf-8")
	res.Header().Set("Cache-Control", "no-store")
	res.WriteHeader(status)
	if err := w.tmpl[name].ExecuteTemplate(res, "base", data); err != nil {
		slog.Error("template failed", "template", name, "err", err)
	}
}

func (w *Web) fail(res http.ResponseWriter, r *http.Request, err error) {
	lang := DetectLang(r)
	status, title, msg := http.StatusInternalServerError, lang.T("err.title"), lang.T("err.generic")
	if e, ok := domain.As(err); ok {
		status = domain.HTTPStatus(err)
		title = lang.T("err.denied")
		msg = e.Message
		switch status {
		case http.StatusNotFound:
			title = lang.T("err.not_found")
		case http.StatusPreconditionRequired, http.StatusConflict, http.StatusPreconditionFailed:
			msg += lang.T("err.retry")
		}
	} else {
		slog.ErrorContext(r.Context(), "dashboard request failed", "err", err)
	}
	w.render(res, status, "error", &pageData{Title: title, Message: msg, User: nil, CSRF: "", BaseURL: w.d.Cfg.PublicBaseURL, Lang: lang})
}

// setLang remembers the reader's language and returns to where they were.
// The choice is a preference cookie: no account data, no CSRF surface.
func (w *Web) setLang(res http.ResponseWriter, r *http.Request) {
	lang := ParseLang(r.URL.Query().Get("l"))
	if lang == "" {
		lang = LangRU
	}
	http.SetCookie(res, &http.Cookie{Name: LangCookie, Value: string(lang), Path: "/", MaxAge: 365 * 24 * 3600,
		HttpOnly: true, Secure: w.d.Sessions.Secure, SameSite: http.SameSiteLaxMode})
	back := r.URL.Query().Get("back")
	if back == "" || !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") || strings.ContainsAny(back, "\\\r\n") {
		back = "/"
		if ref := r.Referer(); ref != "" {
			if u, err := url.Parse(ref); err == nil && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") {
				back = u.Path
			}
		}
	}
	http.Redirect(res, r, back, http.StatusSeeOther)
}

// dashboardJS is the one script the dashboard runs. The CSP admits it by
// hash, so nothing a document or a parameter could bring along ever runs
// here: copying a link, selecting it whole with one click, and asking before
// a destructive form submits. Inline handlers never ran under that CSP,
// which is why the delete confirmation used to be silently missing.
const dashboardJS = `(function(){
document.addEventListener('click',function(e){
var t=e.target;
if(t.matches&&t.matches('[data-select-all]')){t.select()}
var b=t.closest?t.closest('[data-copy]'):null;
if(!b)return;
var f=document.getElementById(b.getAttribute('data-copy'));
if(!f)return;
var done=function(){var old=b.textContent;b.textContent=b.getAttribute('data-copied')||'';b.disabled=true;setTimeout(function(){b.textContent=old;b.disabled=false},1500)};
var legacy=function(){f.select();try{document.execCommand('copy')}catch(x){}done()};
if(navigator.clipboard&&window.isSecureContext){navigator.clipboard.writeText(f.value).then(done,legacy)}else{legacy()}
});
document.addEventListener('submit',function(e){
var f=e.target;
if(f&&f.getAttribute&&f.hasAttribute('data-confirm')&&!window.confirm(f.getAttribute('data-confirm'))){e.preventDefault()}
});
})();`

var dashboardScriptHash = func() string {
	sum := sha256.Sum256([]byte(dashboardJS))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}()

// withDashboardScript puts the script on every page the service renders.
func withDashboardScript(tmpl string) string {
	return strings.Replace(tmpl, "</body>", "<script>"+dashboardJS+"</script></body>", 1)
}

// securityHeaders is the baseline for every page the service itself renders.
func (w *Web) securityHeaders(h http.Header) {
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src '"+dashboardScriptHash+"'; style-src 'unsafe-inline'; img-src 'self' data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
}

func (w *Web) home(res http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(res, r)
		return
	}
	if _, _, err := w.d.Sessions.Load(r); err != nil {
		http.Redirect(res, r, "/login", http.StatusSeeOther)
		return
	}
	http.Redirect(res, r, "/dashboard", http.StatusSeeOther)
}

func (w *Web) login(res http.ResponseWriter, r *http.Request) {
	w.loginPage(res, r, http.StatusOK, "", "")
}

// loginPage draws the login page. Form-login providers (password, ldap) share
// one form slot in the site's style: the chosen one is drawn, the others are
// links that switch to their form (?form=<provider>). A refused login comes
// back to the same form with a notice. External providers (oidc) stay buttons,
// and the dev login stays a link.
func (w *Web) loginPage(res http.ResponseWriter, r *http.Request, status int, notice, selected string) {
	lang := DetectLang(r)
	_, user, err := w.d.Sessions.Load(r)
	next := sanitizeNext(r.PostFormValue("next"))
	if next == "/dashboard" {
		if q := sanitizeNext(r.URL.Query().Get("next")); q != "/dashboard" {
			next = q
		}
	}
	if selected == "" {
		selected = r.FormValue("form")
	}
	variants := make([]loginForm, 0, len(w.d.Providers))
	providers := make([]string, 0, len(w.d.Providers))
	for _, p := range w.d.Providers {
		if form, ok := p.(auth.LoginFormProvider); ok {
			variants = append(variants, loginForm{LoginForm: form.LoginForm(string(lang)), Name: p.Name(), Action: p.CallbackPath()})
			continue
		}
		providers = append(providers, p.Name())
	}
	data := &pageData{Title: lang.T("login.title"), BaseURL: w.d.Cfg.PublicBaseURL, CSRF: w.d.Sessions.EnsureCSRF(res, r), Lang: lang,
		DevLogin: w.d.DevLoginEmail != "", Providers: providers, Next: next, Flash: notice}
	pick := -1
	for i := range variants {
		if variants[i].Name == selected {
			pick = i
		}
	}
	if pick < 0 && len(variants) > 0 {
		pick = 0
	}
	if pick >= 0 {
		data.Form = &variants[pick]
		for i := range variants {
			if i == pick {
				continue
			}
			u := "/login?form=" + url.QueryEscape(variants[i].Name)
			if next != "/dashboard" {
				u += "&next=" + url.QueryEscape(next)
			}
			data.OtherForms = append(data.OtherForms, loginSwitch{Label: switchLabel(lang, variants[i].Name), URL: u})
		}
	}
	if err == nil {
		data.User = user
	}
	w.render(res, status, "login", data)
}

// devLogin signs in a fixed local account without a provider. It exists for
// laptop evaluation only; the configuration refuses it outside a loopback URL.
func (w *Web) devLogin(res http.ResponseWriter, r *http.Request) {
	if w.d.DevLoginEmail == "" {
		http.NotFound(res, r)
		return
	}
	user, err := w.d.Accounts.FindUser(r.Context(), w.d.DevLoginEmail)
	if err != nil {
		if user, err = w.d.Accounts.CreateUser(r.Context(), w.d.DevLoginEmail, DetectLang(r).T("login.dev_user_name")); err != nil {
			w.fail(res, r, err)
			return
		}
	}
	w.welcome(r, user)
	if err := w.d.Sessions.Start(res, r, user.ID); err != nil {
		w.fail(res, r, err)
		return
	}
	if err := w.d.Accounts.RecordLogin(r.Context(), user.ID, "dev"); err != nil {
		slog.WarnContext(r.Context(), "audit entry failed", "action", "login", "err", err)
	}
	http.Redirect(res, r, "/dashboard", http.StatusSeeOther)
}

// welcome seeds the welcome document; a failure must never block a login.
func (w *Web) welcome(r *http.Request, user *domain.User) {
	if w.d.Onboard == nil {
		return
	}
	if err := w.d.Onboard(r.Context(), user.ID, string(DetectLang(r))); err != nil {
		slog.WarnContext(r.Context(), "onboarding failed", "user", user.ID, "err", err)
	}
}

func (w *Web) logout(res http.ResponseWriter, r *http.Request) {
	if err := w.d.Sessions.CheckCSRF(r); err != nil {
		w.fail(res, r, err)
		return
	}
	w.d.Sessions.Logout(res, r)
	http.Redirect(res, r, "/login", http.StatusSeeOther)
}

// begin starts a login flow; next is confined to site-relative paths.
func (w *Web) begin(res http.ResponseWriter, r *http.Request, p auth.LoginProvider) {
	next := sanitizeNext(r.URL.Query().Get("next"))
	// The form providers embed this token; their callback checks it.
	r.Header.Set("X-CSRF-Token", w.d.Sessions.EnsureCSRF(res, r))
	if err := p.Begin(res, r, next); err != nil {
		slog.ErrorContext(r.Context(), "login failed", "provider", p.Name(), "err", err)
		w.fail(res, r, domain.E(domain.KindUnauthorized, "%s", strings.ReplaceAll(DetectLang(r).T("login.begin_failed"), "%s", p.Name())))
	}
}

// finish completes a login flow, binds the identity to a user and starts a session.
func (w *Web) finish(res http.ResponseWriter, r *http.Request, p auth.LoginProvider) {
	id, next, err := p.Finish(res, r)
	if err != nil {
		slog.WarnContext(r.Context(), "login rejected", "provider", p.Name(), "err", err)
		if _, ok := p.(auth.LoginFormProvider); ok {
			// Back to the forms, saying no more than the service knows.
			lang := DetectLang(r)
			notice := lang.T("login.bad_creds")
			if p.Name() == "password" {
				notice = lang.T("login.bad_creds_pw")
			}
			w.loginPage(res, r, http.StatusUnauthorized, notice, p.Name())
			return
		}
		w.fail(res, r, domain.E(domain.KindUnauthorized, "%s", strings.ReplaceAll(DetectLang(r).T("login.finish_failed"), "%v", err.Error())))
		return
	}
	user, err := w.d.Accounts.Provision(r.Context(), *id)
	if err != nil {
		w.fail(res, r, err)
		return
	}
	w.welcome(r, user)
	if err := w.d.Sessions.Start(res, r, user.ID); err != nil {
		w.fail(res, r, err)
		return
	}
	http.Redirect(res, r, next, http.StatusSeeOther)
}

// sanitizeNext allows only same-site paths, deflecting open redirects.
func sanitizeNext(next string) string {
	if next == "" || strings.HasPrefix(next, "/login") {
		return "/dashboard"
	}
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return "/dashboard"
	}
	return next
}

func when(t *time.Time) string {
	if t == nil {
		return "—"
	}
	return t.Local().Format("02.01.2006 15:04")
}

func (w *Web) list(r *http.Request, p *auth.Principal, data *pageData) (string, error) {
	data.Title = data.Lang.T("list.title")
	all, err := w.listAll(r, p)
	if err != nil {
		return "list", err
	}
	view := parseListQuery(r)
	view.All = len(all)
	for i := range all {
		if all[i].Deleted {
			view.Closed++
		}
	}
	matched := applyListFilters(all, view)
	sortArtifacts(matched, view.Sort, view.Dir)
	view.Matched = len(matched)
	if len(matched) > listPageSize {
		matched = matched[:listPageSize]
		view.Truncated = true
	}
	view.Shown = len(matched)
	for i := range matched {
		matched[i].UpdatedAt = localStamp(matched[i].UpdatedAt)
	}
	data.List = view
	data.Artifacts = matched
	return "list", nil
}

// listAll walks the owner's artifacts, closed ones included, page by page.
func (w *Web) listAll(r *http.Request, p *auth.Principal) ([]artifacts.ArtifactInfo, error) {
	if listScanLimit <= 0 {
		return nil, nil
	}
	var all []artifacts.ArtifactInfo
	for offset := 0; offset < listScanLimit; offset += 200 {
		page, err := w.d.Svc.ListArtifactsIncludingClosed(r.Context(), p, 200, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < 200 {
			break
		}
	}
	return all, nil
}

func (w *Web) detail(r *http.Request, p *auth.Principal, data *pageData) (string, error) {
	id := r.PathValue("id")
	info, err := w.d.Svc.GetArtifactIncludingClosed(r.Context(), p, id)
	if err != nil {
		return "", err
	}
	revisions, err := w.d.Svc.RevisionsIncludingClosed(r.Context(), p, id)
	if err != nil {
		return "", err
	}
	info.UpdatedAt = localStamp(info.UpdatedAt)
	for i := range revisions {
		revisions[i].CreatedAt = localStamp(revisions[i].CreatedAt)
	}
	data.Title, data.Artifact, data.Revisions, data.Deleted = info.Title, info, revisions, info.Deleted
	return "detail", nil
}

func localStamp(rfc3339 string) string {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return rfc3339
	}
	return t.Local().Format("02.01.2006 15:04")
}

func (w *Web) connections(r *http.Request, p *auth.Principal, data *pageData) (string, error) {
	data.Title = data.Lang.T("nav.connections.title")
	conns, err := w.d.Accounts.ListConnections(r.Context(), p.UserID)
	if err != nil {
		return "", err
	}
	for _, c := range conns {
		label := c.Label
		if c.Kind == domain.ConnectionSystem {
			label = data.Lang.T("conn.system")
		}
		data.Connections = append(data.Connections, connectionView{ID: c.ID, Label: label, Kind: string(c.Kind),
			CreatedAt: when(&c.CreatedAt), ExpiresAt: when(c.ExpiresAt), LastUsedAt: when(c.LastUsedAt)})
	}
	return "connections", nil
}

func (w *Web) createConnection(r *http.Request, p *auth.Principal) (string, error) {
	ttl, err := time.ParseDuration(r.PostFormValue("ttl"))
	if err != nil {
		return "", domain.Badf("неверный срок действия")
	}
	token, _, err := w.d.Accounts.CreatePAT(r.Context(), p.UserID, r.PostFormValue("label"), ttl, "session")
	if err != nil {
		return "", err
	}
	// The token is shown once: a redirect cannot carry it, so the page renders
	// directly instead of the usual post/redirect/get.
	w.createdToken(r, token, r.PostFormValue("label"), time.Now().UTC().Add(ttl))
	return "", errHandled
}

// errHandled tells the post wrapper that the handler already answered.
var errHandled = errors.New("response already written")

func (w *Web) createdToken(r *http.Request, token, label string, expires time.Time) {
	res := r.Context().Value(writerKey{}).(http.ResponseWriter)
	_, user, _ := w.d.Sessions.Load(r)
	lang := DetectLang(r)
	w.render(res, http.StatusOK, "created", &pageData{Title: lang.T("created.title"), User: user, CSRF: w.d.Sessions.EnsureCSRF(res, r), BaseURL: w.d.Cfg.PublicBaseURL, Lang: lang,
		Token: token, Label: label, ExpiresAt: when(&expires)})
}

type writerKey struct{}

func (w *Web) revokeConnection(r *http.Request, p *auth.Principal) (string, error) {
	if err := w.d.Accounts.RevokeConnection(r.Context(), p.UserID, r.PathValue("id"), "session"); err != nil {
		return "", err
	}
	return "/dashboard/connections", nil
}

func (w *Web) delete(r *http.Request, p *auth.Principal) (string, error) {
	if _, err := w.d.Svc.Delete(r.Context(), p, r.PathValue("id"), parseInt64(r.PostFormValue("version"))); err != nil {
		return "", err
	}
	return "/dashboard", nil
}

func (w *Web) restore(r *http.Request, p *auth.Principal) (string, error) {
	if _, err := w.d.Svc.Restore(r.Context(), p, r.PathValue("id"), parseInt64(r.PostFormValue("version")), w.d.Cfg.Retention.ClosedArtifacts); err != nil {
		return "", err
	}
	return r.Header.Get("Referer"), nil
}

func (w *Web) rollback(r *http.Request, p *auth.Principal) (string, error) {
	if _, err := w.d.Svc.Rollback(r.Context(), p, r.PathValue("id"), r.PostFormValue("build_id"), parseInt64(r.PostFormValue("version"))); err != nil {
		return "", err
	}
	return "/dashboard/artifacts/" + r.PathValue("id"), nil
}

// auditPageSize is how many entries the audit table shows.
const auditPageSize = 200

type auditOption struct{ Value, Label string }

type auditEntryView struct {
	At, Action, TargetID, TargetURL, Via, Detail string
}

// auditView is the audit page: the action filter and the entries it selects.
type auditView struct {
	Action     string // "", or one of domain.AuditActions
	Options    []auditOption
	Filtered   bool
	Entries    []auditEntryView
	Matched    int
	Shown      int
	Truncated  bool
	RetainDays int
}

func (w *Web) audit(r *http.Request, p *auth.Principal, data *pageData) (string, error) {
	data.Title = data.Lang.T("nav.audit.title")
	action := domain.AuditAction(strings.TrimSpace(r.URL.Query().Get("action")))
	if !domain.ValidAuditAction(action) {
		action = ""
	}
	entries, total, err := w.d.Accounts.Audit(r.Context(), p.UserID, action, auditPageSize, 0)
	if err != nil {
		return "", err
	}
	lang := data.Lang
	view := auditView{Action: string(action), Filtered: action != "", Matched: total, RetainDays: int(w.d.Cfg.Retention.Audit / (24 * time.Hour))}
	for _, a := range domain.AuditActions {
		view.Options = append(view.Options, auditOption{Value: string(a), Label: auditLabel(lang, a)})
	}
	for _, e := range entries {
		v := auditEntryView{At: when(&e.At), Action: auditLabel(lang, e.Action), TargetID: e.TargetID, Detail: e.Detail, Via: viaLabel(lang, e.Via)}
		switch e.Action {
		case domain.AuditClose, domain.AuditRestore, domain.AuditRollback:
			v.TargetURL = "/dashboard/artifacts/" + e.TargetID
		case domain.AuditTokenCreate, domain.AuditTokenRevoke:
			v.TargetURL = "/dashboard/connections"
		}
		view.Entries = append(view.Entries, v)
	}
	view.Shown = len(view.Entries)
	view.Truncated = total > view.Shown
	data.Audit = view
	return "audit", nil
}

// versionLabel is how the header shows the build's version: a release or a
// commit hash gets its "v", a development build shows nothing.
func versionLabel(v string) string {
	if v == "" || v == "dev" {
		return ""
	}
	if strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}
