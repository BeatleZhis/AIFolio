// Package app wires the service together: storage, auth, the HTTP surface
// and the build worker. The CLI and the tests are its only clients.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/maintenance"
	"github.com/BeatleZhis/AIFolio/internal/metrics"
	"github.com/BeatleZhis/AIFolio/internal/ratelimit"

	"github.com/BeatleZhis/AIFolio/internal/accounts"
	"github.com/BeatleZhis/AIFolio/internal/api"
	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/auth/ldap"
	"github.com/BeatleZhis/AIFolio/internal/auth/oidc"
	"github.com/BeatleZhis/AIFolio/internal/auth/password"
	"github.com/BeatleZhis/AIFolio/internal/build"
	"github.com/BeatleZhis/AIFolio/internal/build/k8sjob"
	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/mcpserver"
	"github.com/BeatleZhis/AIFolio/internal/onboarding"
	"github.com/BeatleZhis/AIFolio/internal/render"
	"github.com/BeatleZhis/AIFolio/internal/store"
	"github.com/BeatleZhis/AIFolio/internal/store/blobpg"
	"github.com/BeatleZhis/AIFolio/internal/store/blobs3"
	"github.com/BeatleZhis/AIFolio/internal/web"
	"github.com/BeatleZhis/AIFolio/internal/worker"
)

type Options struct {
	Cfg     *config.Config
	Version string
	// Now overrides the clock, for tests.
	Now func() time.Time
}

type App struct {
	Cfg         *config.Config
	version     string
	Store       store.Store
	Svc         *artifacts.Service
	Accounts    *accounts.Accounts
	Sessions    *auth.SessionManager
	Verifiers   auth.Chain
	Providers   []auth.LoginProvider
	OAuthIssuer string
	blobs       store.BlobStore
	closers     []io.Closer
	now         func() time.Time
	// Metrics is the service's Prometheus recorder; it feeds GET /metrics and
	// hears of finished renders and published pages.
	Metrics *metrics.Recorder
	// Limiter bounds requests per client on the login, the MCP endpoint and
	// the API; nil when every limit is 0.
	Limiter *ratelimit.Limiter
}

// Open connects to storage, applies migrations and builds every component.
func Open(ctx context.Context, o Options) (*App, error) {
	cfg := o.Cfg
	if err := cfg.Validate(""); err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, store.MetaConfig{Driver: cfg.Meta.Driver, SQLitePath: cfg.Meta.SQLitePath, PostgresDSN: cfg.Meta.PostgresDSN})
	if err != nil {
		return nil, err
	}
	if err := st.Migrate(ctx); err != nil {
		st.Close()
		return nil, err
	}
	blobs, err := openBlobs(ctx, cfg)
	if err != nil {
		st.Close()
		return nil, err
	}
	a := &App{Cfg: cfg, version: o.Version, Store: st, blobs: blobs, closers: []io.Closer{st}}
	if c, ok := blobs.(io.Closer); ok {
		a.closers = append(a.closers, c)
	}
	bodies := &store.Bodies{Blobs: blobs, InlineMax: cfg.Blob.InlineMax}
	a.now = o.Now
	if a.now == nil {
		a.now = time.Now
	}
	a.Metrics = metrics.New(a.queueState, a.limiterClients, a.limiterErrors)
	if !cfg.RateLimit.Disabled() {
		a.Limiter, err = ratelimit.New(st, ratelimit.Config{Window: cfg.RateLimit.Window, Login: cfg.RateLimit.Login, MCP: cfg.RateLimit.MCP, API: cfg.RateLimit.API}, cfg.RateLimit.TrustedProxies, a.now)
		if err != nil {
			return nil, err
		}
	}
	a.Svc = artifacts.New(artifacts.Deps{Store: st, Bodies: bodies, Limits: cfg.Limits, BaseURL: cfg.ReaderURL(),
		TransferSecret: cfg.TransferSecret, TotalDeadline: cfg.Build.TotalDeadline, Now: o.Now, Metrics: a.Metrics})
	a.Accounts = accounts.New(accounts.Deps{Store: st, AdminEmails: cfg.Auth.AdminEmails, AllowSignup: cfg.Auth.OIDC.AllowSignup, Now: o.Now})
	a.Sessions = &auth.SessionManager{Store: st, Secure: strings.HasPrefix(cfg.PublicBaseURL, "https://"), TTL: cfg.Auth.SessionTTL}

	pat := auth.NewPATVerifier(st, o.Now)
	pat.Touch = func(id string) { a.Accounts.Touch(context.Background(), id) }
	a.Verifiers = auth.Chain{pat}
	for _, name := range cfg.Auth.LoginProviders {
		switch name {
		case "password":
			a.Providers = append(a.Providers, &password.Provider{Store: st,
				MaxFailures: int(cfg.Auth.Password.MaxFailures), LockFor: cfg.Auth.Password.LockFor, Now: o.Now})
		case "oidc":
			ocfg := oidc.Config{Issuer: cfg.Auth.OIDC.Issuer, ClientID: cfg.Auth.OIDC.ClientID, ClientSecret: cfg.Auth.OIDC.ClientSecret,
				Scopes: cfg.Auth.OIDC.Scopes, RoleClaim: cfg.Auth.OIDC.RoleClaim, Audience: cfg.PublicBaseURL + "/mcp",
				PublicBaseURL: cfg.PublicBaseURL, RedirectPath: "/login/oidc/callback"}
			verifier, err := oidc.NewVerifier(ctx, ocfg, a.resolveOIDC)
			if err != nil {
				a.Close()
				return nil, err
			}
			provider, err := oidc.NewProvider(ctx, ocfg, cfg.Auth.SessionSecret, o.Now)
			if err != nil {
				a.Close()
				return nil, err
			}
			a.Verifiers = append(a.Verifiers, verifier)
			a.Providers = append(a.Providers, provider)
			a.OAuthIssuer = cfg.Auth.OIDC.Issuer
		case "ldap":
			l := cfg.Auth.LDAP
			provider, err := ldap.NewProvider(ldap.Config{URL: l.URL, BindDN: l.BindDN, BindPassword: l.BindPassword, BaseDN: l.BaseDN,
				UserFilter: l.UserFilter, GroupBaseDN: l.GroupBaseDN, GroupFilter: l.GroupFilter, StartTLS: l.StartTLS,
				InsecureSkipVerify: l.InsecureSkipVerify, RoleGroups: l.RoleGroups})
			if err != nil {
				a.Close()
				return nil, err
			}
			a.Providers = append(a.Providers, provider)
		}
	}
	names := make([]string, 0, len(a.Providers))
	for _, p := range a.Providers {
		names = append(names, p.Name())
	}
	// A Settings/Secret mix-up once left a pod with the password form while the
	// values named ldap; the log names what this process actually built.
	slog.Info("login providers", "providers", names, "ldap", cfg.Auth.LDAP.URL != "", "oidc", cfg.Auth.OIDC.Issuer != "")
	return a, nil
}

// resolveOIDC binds a verified token to a user and to that OAuth client's
// connection, so every client of one account sees the same artifacts.
func (a *App) resolveOIDC(ctx context.Context, id *auth.Identity, clientID string) (*auth.Principal, error) {
	user, err := a.Accounts.Provision(ctx, *id)
	if err != nil {
		return nil, err
	}
	conn, err := a.Accounts.OAuthConnection(ctx, user.ID, clientID)
	if err != nil {
		return nil, err
	}
	return &auth.Principal{UserID: user.ID, Kind: auth.KindAgent, Email: user.Email, Name: user.DisplayName, Roles: user.Roles, ConnectionID: conn.ID, Via: "oidc"}, nil
}

func openBlobs(ctx context.Context, cfg *config.Config) (store.BlobStore, error) {
	switch cfg.Blob.Driver {
	case "postgres":
		return blobpg.Open(ctx, cfg.Meta.PostgresDSN)
	case "s3":
		return blobs3.New(ctx, cfg.Blob.S3)
	default:
		return store.NewDiskBlobs(cfg.Blob.DiskDir)
	}
}

// OpenStorage connects the metadata and blob stores without migrating and
// without building the service. Read-only commands such as `storage verify`
// use it: opening must not change anything.
func OpenStorage(ctx context.Context, cfg *config.Config) (store.Store, store.BlobStore, func(), error) {
	st, err := store.Open(ctx, store.MetaConfig{Driver: cfg.Meta.Driver, SQLitePath: cfg.Meta.SQLitePath, PostgresDSN: cfg.Meta.PostgresDSN})
	if err != nil {
		return nil, nil, nil, err
	}
	blobs, err := openBlobs(ctx, cfg)
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, err
	}
	closer := func() {
		if c, ok := blobs.(io.Closer); ok {
			_ = c.Close()
		}
		_ = st.Close()
	}
	return st, blobs, closer, nil
}

// Handler builds the full HTTP surface. On the public hosts only the reader
// (and the probes) exist, so a reader hostname can never reach the dashboard.
func (a *App) Handler(ready func() error) http.Handler {
	cfg := a.Cfg
	mux := http.NewServeMux()
	mcp := mcpserver.New(mcpserver.Deps{Svc: a.Svc, Base: cfg.PublicBaseURL, Version: a.version,
		MaxBody: cfg.Limits.MaxSourceBytes*2 + (1 << 20)})
	api.New(api.Deps{Cfg: cfg, Svc: a.Svc, Verifiers: a.Verifiers, MCP: mcp, OAuthIssuer: a.OAuthIssuer, OAuthScopes: cfg.Auth.OIDC.Scopes, Metrics: a.Metrics.Handler(), Limit: a.Limiter}).Register(mux, ready)
	dashboard, err := web.New(web.Deps{Limit: a.Limiter, Cfg: cfg, Svc: a.Svc, Accounts: a.Accounts, Sessions: a.Sessions, Providers: a.Providers, DevLoginEmail: cfg.Auth.DevLoginEmail, Onboard: a.onboard, Version: a.version})
	if err != nil {
		panic(err)
	}
	dashboard.Register(mux)

	public := map[string]bool{}
	for _, h := range cfg.PublicHosts {
		public[strings.ToLower(h)] = true
	}
	counted := a.Metrics.Middleware(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(public) > 0 && public[hostname(r.Host)] {
			p := r.URL.Path
			// A public host serves documents, the probes and the brand icons a
			// document's tab asks for — nothing else of the dashboard.
			if !strings.HasPrefix(p, "/d/") && p != "/healthz" && p != "/readyz" &&
				p != "/favicon.ico" && p != "/favicon.svg" && p != "/apple-touch-icon.png" {
				http.NotFound(w, r)
				return
			}
		}
		counted.ServeHTTP(w, r)
	})
}

// queueState reads the build queue for the metrics scrape: every replica
// shows the same numbers because they come from the metadata store.
func (a *App) queueState(ctx context.Context) (metrics.QueueState, error) {
	var qs metrics.QueueState
	err := a.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		queued, err := q.CountBuildsByStatus(ctx, domain.BuildQueued)
		if err != nil {
			return err
		}
		running, err := q.CountBuildsByStatus(ctx, domain.BuildRunning)
		if err != nil {
			return err
		}
		oldest, err := q.OldestBuildCreatedAt(ctx, domain.BuildQueued)
		if err != nil {
			return err
		}
		qs.Queued, qs.Running = float64(queued), float64(running)
		if oldest != nil {
			qs.OldestQueuedAge = max(0, a.now().Sub(*oldest).Seconds())
		}
		return nil
	})
	return qs, err
}

func hostname(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return strings.ToLower(h)
	}
	return strings.ToLower(host)
}

// Janitor returns the storage maintenance pass, or nil when it is switched off.
func (a *App) Janitor() *maintenance.Janitor {
	if a.Cfg.Retention.Interval <= 0 {
		return nil
	}
	r := a.Cfg.Retention
	cfg := maintenance.Config{Interval: r.Interval, FailedBuilds: r.FailedBuilds, ClosedArtifacts: r.ClosedArtifacts, OrphanGrace: r.OrphanGrace, Audit: r.Audit}
	if a.Limiter != nil {
		cfg.RateLimitWindow = a.Cfg.RateLimit.Window
	}
	return maintenance.New(maintenance.Deps{Store: a.Store, Bodies: a.blobs,
		Retention: cfg, Log: slog.Default().With("component", "maintenance")})
}

// limiterErrors is how many requests the limiter could not count.
func (a *App) limiterErrors() int64 {
	if a.Limiter == nil {
		return 0
	}
	return a.Limiter.Errors.Load()
}

// limiterClients is how many clients the rate limiter tracks, per scope: with
// limits on and one client behind a proxy, a count that never rises above one
// means the proxy is not in AIFOLIO_TRUSTED_PROXIES and everybody shares a budget.
func (a *App) limiterClients(ctx context.Context) map[string]int64 {
	if a.Limiter == nil {
		return nil
	}
	return a.Limiter.Clients(ctx)
}

// Worker returns a worker using the configured executor.
func (a *App) Worker() (*worker.Worker, error) {
	cfg := a.Cfg
	var exec build.Executor
	var err error
	switch cfg.Build.Executor {
	case "k8sjob":
		k := cfg.Build.K8s
		exec, err = k8sjob.NewExecutor(k8sjob.Options{Namespace: k.Namespace, RendererImage: k.RendererImage, TransferImage: k.TransferImage,
			ServiceAccount: k.ServiceAccount, ImagePullSecrets: k.ImagePullSecrets, TransferURL: k.TransferURL,
			RenderTimeout: cfg.Build.RenderTimeout, TotalDeadline: cfg.Build.TotalDeadline})
		if err != nil {
			return nil, err
		}
	default:
		// In-process renders: development and tests only, the host is not isolated from the renderer.
		exec = &build.Local{Transfer: a.Svc.InProcessTransfer(), Options: render.Options{QuartoBin: cfg.Build.QuartoBin,
			VendorDir: cfg.Build.VendorDir, Wrapper: cfg.Build.Wrapper, Timeout: cfg.Build.RenderTimeout, MaxHTML: cfg.Limits.MaxHTMLBytes}}
	}
	return worker.New(worker.Deps{Svc: a.Svc, Store: a.Store, Executor: exec, MaxRunning: cfg.Build.MaxRunning, PollInterval: cfg.Build.PollInterval,
		TotalDeadline: cfg.Build.TotalDeadline, StagingTTL: cfg.Build.StagingTTL,
		// The janitor shares the worker's stores and clock; with Retention.Interval
		// at 0 it is left out and nothing is ever forgotten.
		Maintenance: a.Janitor(), Metrics: a.Metrics,
		Log: slog.Default().With("component", "worker")}), nil
}

// Close releases storage.
func (a *App) Close() error {
	var errs []error
	for i := len(a.closers) - 1; i >= 0; i-- {
		if a.closers[i] != nil {
			if err := a.closers[i].Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// onboard publishes the welcome document for a user; it is idempotent, so
// every login may call it.
func (a *App) onboard(ctx context.Context, userID, lang string) error {
	_, err := a.Onboard(ctx, userID, lang)
	return err
}

// Onboard seeds the welcome document through the user's system connection, in
// the language the user signed in with.
func (a *App) Onboard(ctx context.Context, userID, lang string) (*artifacts.Published, error) {
	conn, err := a.Accounts.SystemConnection(ctx, userID)
	if err != nil {
		return nil, err
	}
	p := &auth.Principal{UserID: userID, Kind: auth.KindAgent, Name: conn.Label, ConnectionID: conn.ID, Via: "system"}
	return a.Svc.Publish(ctx, artifacts.PublishInput{Principal: p, IdempotencyKey: onboarding.Key(lang),
		Source: artifacts.Source{Filename: "overview.md", Data: []byte(onboarding.Overview(a.Cfg.PublicBaseURL, lang)), Format: domain.FormatMarkdown}})
}

// EnsureAccount returns the account with this email or id, creating it when it
// does not exist yet; a new account gets the welcome document queued. It is the
// bootstrap behind "token create": an administrator who may mint tokens need
// not create the account first.
func (a *App) EnsureAccount(ctx context.Context, idOrEmail, name string) (*domain.User, bool, error) {
	u, err := a.Accounts.FindUser(ctx, idOrEmail)
	if err == nil {
		return u, false, nil
	}
	if !domain.IsKind(err, domain.KindNotFound) {
		return nil, false, err
	}
	u, err = a.Accounts.CreateUser(ctx, domain.NormalizeEmail(idOrEmail), name)
	if err != nil {
		return nil, false, err
	}
	if _, err := a.Onboard(ctx, u.ID, "ru"); err != nil {
		return nil, true, fmt.Errorf("account created, but the welcome document could not be queued: %w", err)
	}
	return u, true, nil
}

// EnsureAdmin creates the administrator account the configuration names and
// keeps its password equal to the configured value: whatever stands behind
// that value, a Secret usually, is the source of truth. Every API replica
// runs it at start; it is idempotent, so they may overlap.
func (a *App) EnsureAdmin(ctx context.Context) error {
	email, secret := a.Cfg.Auth.BootstrapAdminEmail, a.Cfg.Auth.BootstrapAdminPassword
	if email == "" {
		return nil
	}
	hash, err := password.Hash(secret)
	if err != nil {
		return err
	}
	user, _, err := a.EnsureAccount(ctx, email, "Administrator")
	if err != nil {
		return err
	}
	if err := a.Accounts.SetPassword(ctx, user.ID, hash); err != nil {
		return err
	}
	slog.InfoContext(ctx, "administrator account ensured", "user", user.ID)
	return nil
}

// OnboardAll seeds the document for every account that has no artifacts yet,
// so an upgrade introduces it to existing users exactly once.
func (a *App) OnboardAll(ctx context.Context) error {
	var users []domain.User
	err := a.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		users, err = q.ListUsers(ctx)
		return err
	})
	if err != nil {
		return err
	}
	for i := range users {
		var n int64
		err := a.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
			var err error
			n, err = q.CountArtifacts(ctx, users[i].ID)
			return err
		})
		if err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := a.Onboard(ctx, users[i].ID, "ru"); err != nil {
			slog.WarnContext(ctx, "onboarding failed", "user", users[i].ID, "err", err)
		}
	}
	return nil
}
