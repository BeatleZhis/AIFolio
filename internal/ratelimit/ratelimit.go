// Package ratelimit bounds what one client may ask of the service per window
// of time: brute force on the login, overload on the MCP endpoint and the
// HTTP API. The counters live in the metadata store, so replicas behind one
// balancer spend one budget; a window that passed resets by itself; the
// maintenance pass drops the rows of windows long gone.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

// Scopes: the login forms, the MCP endpoint and the HTTP API. Each has its
// own limit and its own counters.
const (
	ScopeLogin = "login"
	ScopeMCP   = "mcp"
	ScopeAPI   = "api"
)

// Config is the policy: requests per client per Window; 0 leaves a scope alone.
type Config struct {
	Window time.Duration
	Login  int
	MCP    int
	API    int
}

func (c Config) limit(scope string) int {
	switch scope {
	case ScopeLogin:
		return c.Login
	case ScopeMCP:
		return c.MCP
	case ScopeAPI:
		return c.API
	}
	return 0
}

func (c Config) disabled() bool { return c.Login <= 0 && c.MCP <= 0 && c.API <= 0 }

// Limiter counts requests in the metadata store.
type Limiter struct {
	st      store.Store
	cfg     Config
	trusted []*net.IPNet
	now     func() time.Time
	// Errors counts the requests that went through uncounted because the
	// store refused the counter; the metrics show it, the log names the cause.
	Errors atomic.Int64
}

// New parses the trusted proxies (CIDRs; a bare address is its /32) and
// returns a limiter. With every limit at 0 it never touches the store.
func New(st store.Store, cfg Config, trustedProxies []string, now func() time.Time) (*Limiter, error) {
	if cfg.Window <= 0 {
		cfg.Window = time.Minute
	}
	var trusted []*net.IPNet
	for _, p := range trustedProxies {
		if p == "" {
			continue
		}
		if !strings.Contains(p, "/") {
			p += "/32"
		}
		_, n, err := net.ParseCIDR(p)
		if err != nil {
			return nil, fmt.Errorf("AIFOLIO_TRUSTED_PROXIES: %q is not a network", p)
		}
		trusted = append(trusted, n)
	}
	if now == nil {
		now = time.Now
	}
	return &Limiter{st: st, cfg: cfg, trusted: trusted, now: now}, nil
}

// Client of a request is the address it came from. Behind a trusted proxy it
// is the address the proxy recorded in X-Forwarded-For — the last entry that
// is not itself a trusted proxy, so a client cannot choose its own key by
// sending the header. Without trusted proxies the header is ignored and the
// peer address is the client.
func (l *Limiter) Client(r *http.Request) string {
	peer := remoteIP(r)
	if !l.trustedPeer(peer) {
		return peer
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		ip := strings.TrimSpace(hops[i])
		if ip == "" || l.trustedPeer(ip) {
			continue
		}
		return ip
	}
	return peer
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host
}

func (l *Limiter) trustedPeer(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	for _, n := range l.trusted {
		if n.Contains(parsed) {
			return true
		}
	}
	return false
}

// Key of a client in a scope. Authenticated requests are counted per
// connection — the token or OAuth client in use — so one address shared by
// many agents is not one client; everything else is counted per address.
func Key(p *auth.Principal, client string) string {
	if p != nil && p.ConnectionID != "" {
		return "conn:" + p.ConnectionID
	}
	if p != nil && p.UserID != "" {
		return "user:" + p.UserID
	}
	return "ip:" + client
}

// Allow spends one request of the scope for the key and returns the refusal
// once the limit is passed: a domain error carrying the time until the window
// ends. A scope without a limit is always allowed.
func (l *Limiter) Allow(ctx context.Context, scope, key string) error {
	limit := l.cfg.limit(scope)
	if limit <= 0 || key == "" {
		return nil
	}
	window := l.now().UTC().Truncate(l.cfg.Window)
	var count int
	err := l.st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		count, err = q.HitRateLimit(ctx, scope, key, window)
		return err
	})
	if err != nil {
		// A counter that cannot be written must not become a blanket refusal:
		// the request goes through uncounted, and the failure is counted and
		// logged — a limiter that silently stopped limiting is worse than none.
		l.Errors.Add(1)
		slog.WarnContext(ctx, "rate limit counter failed; request allowed uncounted", "scope", scope, "err", err)
		return nil
	}
	if count <= limit {
		return nil
	}
	e := domain.E(domain.KindRateLimited, "too many requests: the limit is %d per %s, try again later", limit, l.cfg.Window)
	e.RetryAfter = window.Add(l.cfg.Window).Sub(l.now()).Round(time.Second)
	if e.RetryAfter < time.Second {
		e.RetryAfter = time.Second
	}
	return e
}

// Purge drops the windows that ended; the maintenance pass calls it.
func (l *Limiter) Purge(ctx context.Context) (int64, error) {
	if l.cfg.disabled() {
		return 0, nil
	}
	before := l.now().UTC().Add(-l.cfg.Window)
	var n int64
	err := l.st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		n, err = q.PurgeRateLimits(ctx, before)
		return err
	})
	return n, err
}

// Clients is how many clients are tracked per scope, for the metrics.
func (l *Limiter) Clients(ctx context.Context) map[string]int64 {
	out := map[string]int64{}
	if l.cfg.disabled() {
		return out
	}
	_ = l.st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		out, _ = q.CountRateLimitClients(ctx)
		return nil
	})
	return out
}

// RetryAfter is the header value for a refusal; empty when there is none.
func RetryAfter(err error) string {
	var e *domain.Error
	if errors.As(err, &e) && e.RetryAfter >= time.Second {
		return strconv.Itoa(int(e.RetryAfter.Round(time.Second) / time.Second))
	}
	return ""
}
