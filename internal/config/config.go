// Package config loads service configuration from AIFOLIO_* environment
// variables and validates it per process role.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth/password"
	"github.com/BeatleZhis/AIFolio/internal/domain"
)

const EnvPrefix = "AIFOLIO_"

type Config struct {
	// PublicBaseURL is the origin users reach the service at, without a trailing slash.
	PublicBaseURL string
	// PublicHosts are hostnames that only serve the public reader. The first
	// of them is where public document links point; see ReaderURL.
	PublicHosts []string
	ListenAddr  string
	// WorkerListenAddr is where the worker command serves /metrics: the
	// renders a worker ends itself are counted in its memory, so its own
	// exporter is the only way they reach Prometheus. Empty switches it off.
	WorkerListenAddr string
	LogLevel         string
	TransferSecret   string

	Meta      MetaConfig
	Blob      BlobConfig
	Limits    domain.Limits
	Build     BuildConfig
	Retention RetentionConfig
	RateLimit RateLimitConfig
	Auth      AuthConfig
}

// Disabled reports whether every limit is 0.
func (c RateLimitConfig) Disabled() bool { return c.Login <= 0 && c.MCP <= 0 && c.API <= 0 }

// RateLimitConfig bounds requests per client per window, by surface; 0 leaves
// a surface alone. Behind a proxy the client is the address the proxy
// recorded, but only for proxies in TrustedProxies: with none, every request
// through the proxy is one client.
type RateLimitConfig struct {
	Window          time.Duration
	Login, MCP, API int
	TrustedProxies  []string
}

// RetentionConfig is the maintenance pass of the worker: how often it runs
// and what it is allowed to forget.
type RetentionConfig struct {
	// Interval is the period between passes; 0 switches the pass off.
	Interval time.Duration
	// FailedBuilds is how long a failed or cancelled build keeps its source
	// and error text; 0 keeps them forever.
	FailedBuilds time.Duration
	// ClosedArtifacts is how long a closed link can be restored before the
	// artifact is deleted for good, with its builds and bodies.
	ClosedArtifacts time.Duration
	// OrphanGrace is how long an unreferenced object must exist before the
	// pass deletes it: an upload in progress is unreferenced until its build
	// row refers to it.
	OrphanGrace time.Duration
	// Audit is how long audit entries are kept; 0 keeps them forever.
	Audit time.Duration
}

type MetaConfig struct {
	Driver      string // sqlite | postgres
	SQLitePath  string
	PostgresDSN string
}

type BlobConfig struct {
	Driver    string // disk | postgres | s3
	DiskDir   string
	InlineMax int
	S3        S3Config
}

type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	PathStyle bool
}

type BuildConfig struct {
	Executor  string // local | k8sjob
	QuartoBin string
	VendorDir string
	// Wrapper is looked up on PATH and run in front of Quarto when present.
	Wrapper       string
	MaxRunning    int
	RenderTimeout time.Duration
	// TotalDeadline bounds a running build before the worker gives up on it.
	TotalDeadline time.Duration
	PollInterval  time.Duration
	// StagingTTL bounds a build whose source upload never completed.
	StagingTTL time.Duration
	K8s        K8sConfig
}

type K8sConfig struct {
	Namespace        string
	RendererImage    string
	TransferImage    string
	ServiceAccount   string
	ImagePullSecrets []string
	TransferURL      string
}

type AuthConfig struct {
	SessionSecret string
	// DevLoginEmail enables a password-less local login as this account. It is
	// for laptop evaluation only and is refused unless PUBLIC_BASE_URL is on
	// loopback.
	DevLoginEmail  string
	SessionTTL     time.Duration
	LoginProviders []string // password, oidc, ldap
	AdminEmails    []string
	OIDC           OIDCConfig
	LDAP           LDAPConfig
	// BootstrapAdminEmail and BootstrapAdminPassword name the administrator
	// account created at startup; one goes with the other.
	BootstrapAdminEmail    string
	BootstrapAdminPassword string
	Password               PasswordConfig
}

// PasswordConfig bounds the built-in password login.
type PasswordConfig struct {
	// MaxFailures wrong attempts in a row lock the account for LockFor.
	MaxFailures int64
	LockFor     time.Duration
}

type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       []string
	// RoleClaim names the claim holding role or group names; Keycloak's
	// nested realm_access.roles is understood as well.
	RoleClaim   string
	AllowSignup bool
}

type LDAPConfig struct {
	URL                string
	BindDN             string
	BindPassword       string
	BaseDN             string
	UserFilter         string
	GroupBaseDN        string
	GroupFilter        string
	StartTLS           bool
	InsecureSkipVerify bool
	// RoleGroups maps a group name to the role it grants.
	RoleGroups map[string]string
}

func env(name string) (string, bool) {
	v, ok := os.LookupEnv(EnvPrefix + name)
	return strings.TrimSpace(v), ok && v != ""
}

func str(name, def string) string {
	if v, ok := env(name); ok {
		return v
	}
	return def
}

func list(name string) []string {
	v, ok := env(name)
	if !ok {
		return nil
	}
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

type parser struct{ errs []error }

// ReaderURL is the origin public document links point at: the first of
// PublicHosts when a reader host is configured, otherwise the service's own
// origin, which then serves the reader too. The scheme is always the one of
// PublicBaseURL: the hosts of one installation share it.
func (c *Config) ReaderURL() string {
	if len(c.PublicHosts) == 0 {
		return c.PublicBaseURL
	}
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil || u.Scheme == "" {
		return c.PublicBaseURL
	}
	return u.Scheme + "://" + c.PublicHosts[0]
}

func (p *parser) integer(name string, def int64) int64 {
	v, ok := env(name)
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s%s: %w", EnvPrefix, name, err))
		return def
	}
	return n
}

func (p *parser) duration(name string, def time.Duration) time.Duration {
	v, ok := env(name)
	if !ok {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s%s: %w", EnvPrefix, name, err))
		return def
	}
	return d
}

func (p *parser) boolean(name string, def bool) bool {
	v, ok := env(name)
	if !ok {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s%s: %w", EnvPrefix, name, err))
		return def
	}
	return b
}

func (p *parser) pairs(name string) map[string]string {
	out := map[string]string{}
	for _, item := range list(name) {
		k, v, ok := strings.Cut(item, "=")
		if !ok || k == "" || v == "" {
			p.errs = append(p.errs, fmt.Errorf("%s%s: expected GROUP=ROLE, got %q", EnvPrefix, name, item))
			continue
		}
		out[k] = v
	}
	return out
}

// Load reads the environment. It does not validate; call Validate per role.
func Load() (*Config, error) {
	p := &parser{}
	c := &Config{}
	c.PublicBaseURL = strings.TrimRight(str("PUBLIC_BASE_URL", ""), "/")
	c.PublicHosts = list("PUBLIC_HOSTS")
	c.ListenAddr = str("LISTEN_ADDR", ":8080")
	c.WorkerListenAddr = str("WORKER_LISTEN_ADDR", ":9090")
	c.LogLevel = str("LOG_LEVEL", "info")
	c.TransferSecret = str("TRANSFER_SECRET", "")

	c.Meta = MetaConfig{
		Driver:      str("META_DRIVER", "sqlite"),
		SQLitePath:  str("META_SQLITE_PATH", "data/aifolio.db"),
		PostgresDSN: str("META_POSTGRES_DSN", ""),
	}
	c.Blob = BlobConfig{
		Driver:    str("BLOB_DRIVER", "disk"),
		DiskDir:   str("BLOB_DISK_DIR", "data/blobs"),
		InlineMax: int(p.integer("BLOB_INLINE_MAX", 256<<10)),
		S3: S3Config{
			Endpoint:  str("BLOB_S3_ENDPOINT", ""),
			Bucket:    str("BLOB_S3_BUCKET", ""),
			Region:    str("BLOB_S3_REGION", "us-east-1"),
			AccessKey: str("BLOB_S3_ACCESS_KEY", ""),
			SecretKey: str("BLOB_S3_SECRET_KEY", ""),
			PathStyle: p.boolean("BLOB_S3_PATH_STYLE", true),
		},
	}
	c.Limits = domain.Limits{
		MaxSourceBytes:         p.integer("MAX_SOURCE_BYTES", 20<<20),
		MaxHTMLBytes:           p.integer("MAX_HTML_BYTES", 50<<20),
		MaxQueued:              int(p.integer("MAX_QUEUED", 20)),
		MaxArtifactsPerUser:    p.integer("MAX_ARTIFACTS_PER_USER", 200),
		MaxBytesPerUser:        p.integer("MAX_BYTES_PER_USER", 512<<20),
		MaxVersionsPerArtifact: int(p.integer("MAX_VERSIONS_PER_ARTIFACT", 10)),
		RetryAfter:             p.duration("RETRY_AFTER", 30*time.Second),
	}
	c.Build = BuildConfig{
		Executor:      str("BUILD_EXECUTOR", "local"),
		QuartoBin:     str("BUILD_QUARTO_BIN", "quarto"),
		VendorDir:     str("BUILD_VENDOR_DIR", ""),
		Wrapper:       str("BUILD_WRAPPER", "offline"),
		MaxRunning:    int(p.integer("BUILD_MAX_RUNNING", 2)),
		RenderTimeout: p.duration("BUILD_RENDER_TIMEOUT", 120*time.Second),
		TotalDeadline: p.duration("BUILD_TOTAL_DEADLINE", 600*time.Second),
		PollInterval:  p.duration("BUILD_POLL_INTERVAL", 3*time.Second),
		StagingTTL:    p.duration("BUILD_STAGING_TTL", 10*time.Minute),
		K8s: K8sConfig{
			Namespace:        str("BUILD_K8S_NAMESPACE", "aifolio"),
			RendererImage:    str("BUILD_K8S_RENDERER_IMAGE", ""),
			TransferImage:    str("BUILD_K8S_TRANSFER_IMAGE", ""),
			ServiceAccount:   str("BUILD_K8S_SERVICE_ACCOUNT", "aifolio-build"),
			ImagePullSecrets: list("BUILD_K8S_IMAGE_PULL_SECRETS"),
			TransferURL:      str("BUILD_TRANSFER_URL", ""),
		},
	}
	c.Retention = RetentionConfig{
		Interval:        p.duration("RETENTION_INTERVAL", time.Hour),
		FailedBuilds:    p.duration("RETENTION_FAILED_BUILDS", 7*24*time.Hour),
		ClosedArtifacts: p.duration("RETENTION_CLOSED_ARTIFACTS", 30*24*time.Hour),
		OrphanGrace:     p.duration("RETENTION_ORPHAN_GRACE", time.Hour),
		Audit:           p.duration("RETENTION_AUDIT", 365*24*time.Hour),
	}
	c.RateLimit = RateLimitConfig{
		Window:         p.duration("RATELIMIT_WINDOW", time.Minute),
		Login:          int(p.integer("RATELIMIT_LOGIN", 0)),
		MCP:            int(p.integer("RATELIMIT_MCP", 0)),
		API:            int(p.integer("RATELIMIT_API", 0)),
		TrustedProxies: list("TRUSTED_PROXIES"),
	}
	c.Auth = AuthConfig{
		SessionSecret:          str("AUTH_SESSION_SECRET", ""),
		DevLoginEmail:          str("DEV_LOGIN_EMAIL", ""),
		SessionTTL:             p.duration("AUTH_SESSION_TTL", 30*24*time.Hour),
		LoginProviders:         list("AUTH_LOGIN_PROVIDERS"),
		BootstrapAdminEmail:    str("AUTH_BOOTSTRAP_ADMIN_EMAIL", ""),
		BootstrapAdminPassword: str("AUTH_BOOTSTRAP_ADMIN_PASSWORD", ""),
		Password: PasswordConfig{
			MaxFailures: p.integer("AUTH_PASSWORD_MAX_FAILURES", 5),
			LockFor:     p.duration("AUTH_PASSWORD_LOCK_FOR", 15*time.Minute),
		},
		AdminEmails: list("AUTH_ADMIN_EMAILS"),
		OIDC: OIDCConfig{
			Issuer:       str("OIDC_ISSUER", ""),
			ClientID:     str("OIDC_CLIENT_ID", ""),
			ClientSecret: str("OIDC_CLIENT_SECRET", ""),
			Scopes:       list("OIDC_SCOPES"),
			RoleClaim:    str("OIDC_ROLE_CLAIM", "groups"),
			AllowSignup:  p.boolean("OIDC_ALLOW_SIGNUP", true),
		},
		LDAP: LDAPConfig{
			URL:                str("LDAP_URL", ""),
			BindDN:             str("LDAP_BIND_DN", ""),
			BindPassword:       str("LDAP_BIND_PASSWORD", ""),
			BaseDN:             str("LDAP_BASE_DN", ""),
			UserFilter:         str("LDAP_USER_FILTER", "(uid=%s)"),
			GroupBaseDN:        str("LDAP_GROUP_BASE_DN", ""),
			GroupFilter:        str("LDAP_GROUP_FILTER", "(member=%s)"),
			StartTLS:           p.boolean("LDAP_STARTTLS", true),
			InsecureSkipVerify: p.boolean("LDAP_INSECURE_SKIP_VERIFY", false),
			RoleGroups:         p.pairs("LDAP_ROLE_GROUPS"),
		},
	}
	if len(c.Auth.OIDC.Scopes) == 0 {
		c.Auth.OIDC.Scopes = []string{"openid", "email", "profile"}
	}
	if c.Auth.LoginProviders == nil {
		switch {
		case c.Auth.OIDC.Issuer != "":
			c.Auth.LoginProviders = []string{"oidc"}
		case c.Auth.LDAP.URL != "":
			c.Auth.LoginProviders = []string{"ldap"}
		}
	}
	if len(p.errs) > 0 {
		return nil, errors.Join(p.errs...)
	}
	return c, nil
}

// Validate checks the settings a role needs: "serve", "worker" or "" (CLI).
func (c *Config) Validate(role string) error {
	var errs []string
	need := func(cond bool, msg string) {
		if !cond {
			errs = append(errs, msg)
		}
	}
	switch c.Meta.Driver {
	case "sqlite":
	case "postgres":
		need(c.Meta.PostgresDSN != "", "AIFOLIO_META_POSTGRES_DSN is required")
	default:
		errs = append(errs, "AIFOLIO_META_DRIVER must be sqlite or postgres")
	}
	switch c.Blob.Driver {
	case "disk":
	case "postgres":
		need(c.Meta.Driver == "postgres", "AIFOLIO_BLOB_DRIVER=postgres requires AIFOLIO_META_DRIVER=postgres")
	case "s3":
		need(c.Blob.S3.Endpoint != "" && c.Blob.S3.Bucket != "", "AIFOLIO_BLOB_S3_ENDPOINT and AIFOLIO_BLOB_S3_BUCKET are required")
		need(c.Blob.S3.AccessKey != "" && c.Blob.S3.SecretKey != "", "AIFOLIO_BLOB_S3_ACCESS_KEY and AIFOLIO_BLOB_S3_SECRET_KEY are required")
	default:
		errs = append(errs, "AIFOLIO_BLOB_DRIVER must be disk, postgres or s3")
	}
	need(c.Blob.InlineMax >= 0, "AIFOLIO_BLOB_INLINE_MAX must not be negative")
	need(c.Retention.Interval >= 0, "AIFOLIO_RETENTION_INTERVAL must not be negative")
	need(c.Retention.FailedBuilds >= 0, "AIFOLIO_RETENTION_FAILED_BUILDS must not be negative")
	need(c.Retention.ClosedArtifacts > 0, "AIFOLIO_RETENTION_CLOSED_ARTIFACTS must be positive")
	need(c.Retention.OrphanGrace > 0, "AIFOLIO_RETENTION_ORPHAN_GRACE must be positive")
	need(c.Retention.Audit >= 0, "AIFOLIO_RETENTION_AUDIT must not be negative")
	need(c.RateLimit.Disabled() || c.RateLimit.Window > 0, "AIFOLIO_RATELIMIT_WINDOW must be positive when a limit is set")
	need(c.RateLimit.Login >= 0 && c.RateLimit.MCP >= 0 && c.RateLimit.API >= 0, "AIFOLIO_RATELIMIT_LOGIN, _MCP and _API must not be negative")
	for _, p := range c.RateLimit.TrustedProxies {
		if !strings.Contains(p, "/") {
			p += "/32"
		}
		_, _, err := net.ParseCIDR(p)
		need(err == nil, "AIFOLIO_TRUSTED_PROXIES must list networks (CIDR or address)")
	}
	need(c.Build.MaxRunning > 0, "AIFOLIO_BUILD_MAX_RUNNING must be positive")
	switch c.Build.Executor {
	case "local", "k8sjob":
	default:
		errs = append(errs, "AIFOLIO_BUILD_EXECUTOR must be local or k8sjob")
	}
	if c.TransferSecret != "" {
		need(len(c.TransferSecret) >= 32, "AIFOLIO_TRANSFER_SECRET must be at least 32 characters")
	}
	need(c.Auth.Password.MaxFailures >= 0, "AIFOLIO_AUTH_PASSWORD_MAX_FAILURES must not be negative")
	need(c.Auth.Password.LockFor >= 0, "AIFOLIO_AUTH_PASSWORD_LOCK_FOR must not be negative")
	if (c.Auth.BootstrapAdminEmail == "") != (c.Auth.BootstrapAdminPassword == "") {
		errs = append(errs, "AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL and AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD go together")
	}
	if c.Auth.BootstrapAdminEmail != "" {
		need(strings.Contains(c.Auth.BootstrapAdminEmail, "@"), "AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL must be an email")
		need(password.Valid(c.Auth.BootstrapAdminPassword), "AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD must be 8 to 1024 characters")
	}
	switch role {
	case "serve":
		need(c.PublicBaseURL != "", "AIFOLIO_PUBLIC_BASE_URL is required")
		need(strings.HasPrefix(c.PublicBaseURL, "https://") || strings.HasPrefix(c.PublicBaseURL, "http://"),
			"AIFOLIO_PUBLIC_BASE_URL must be an absolute http(s) URL")
		for _, h := range c.PublicHosts {
			// A host is matched against the Host header as it is: no scheme,
			// no path, no padding.
			need(h != "" && !strings.Contains(h, "://") && !strings.ContainsAny(h, "/@ ") && h == strings.TrimSpace(h),
				"AIFOLIO_PUBLIC_HOSTS entries must be bare hostnames, got "+strconv.Quote(h))
		}
		if c.Auth.DevLoginEmail != "" {
			need(isLoopback(c.PublicBaseURL), "AIFOLIO_DEV_LOGIN_EMAIL is only allowed when AIFOLIO_PUBLIC_BASE_URL is on loopback")
		}
		if len(c.Auth.LoginProviders) > 0 || c.Auth.DevLoginEmail != "" {
			need(len(c.Auth.SessionSecret) >= 32, "AIFOLIO_AUTH_SESSION_SECRET must be at least 32 characters when a login provider is enabled")
		}
		for _, p := range c.Auth.LoginProviders {
			switch p {
			case "password":
			case "oidc":
				need(c.Auth.OIDC.Issuer != "" && c.Auth.OIDC.ClientID != "" && c.Auth.OIDC.ClientSecret != "",
					"AIFOLIO_OIDC_ISSUER, AIFOLIO_OIDC_CLIENT_ID and AIFOLIO_OIDC_CLIENT_SECRET are required")
			case "ldap":
				need(c.Auth.LDAP.URL != "" && c.Auth.LDAP.BaseDN != "", "AIFOLIO_LDAP_URL and AIFOLIO_LDAP_BASE_DN are required")
			default:
				errs = append(errs, "unknown AIFOLIO_AUTH_LOGIN_PROVIDERS entry "+p)
			}
		}
	case "worker":
		if c.Build.Executor == "k8sjob" {
			k := c.Build.K8s
			need(k.Namespace != "" && k.RendererImage != "" && k.TransferImage != "" && k.TransferURL != "",
				"AIFOLIO_BUILD_K8S_NAMESPACE, AIFOLIO_BUILD_K8S_RENDERER_IMAGE, AIFOLIO_BUILD_K8S_TRANSFER_IMAGE and AIFOLIO_BUILD_TRANSFER_URL are required")
			need(len(c.TransferSecret) >= 32, "AIFOLIO_TRANSFER_SECRET must be at least 32 characters")
		}
	}
	if len(errs) > 0 {
		return errors.New("invalid configuration: " + strings.Join(errs, "; "))
	}
	return nil
}

// isLoopback reports whether the URL's host is a loopback address.
func isLoopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
