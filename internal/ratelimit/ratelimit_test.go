package ratelimit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

func newStore(t *testing.T) store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.MetaConfig{Driver: "sqlite", SQLitePath: t.TempDir() + "/meta.db"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func request(remote string, headers map[string]string) *http.Request {
	r := httptest.NewRequest("POST", "/login/password", nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func TestClientBehindTrustedProxies(t *testing.T) {
	l, err := New(nil, Config{}, []string{"10.0.0.0/8", "2001:db8::/32", "192.0.2.10"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		remote  string
		headers map[string]string
		want    string
	}{
		// Direct peers are themselves, whatever headers they send.
		{"203.0.113.5:4000", map[string]string{"X-Forwarded-For": "1.1.1.1"}, "203.0.113.5"},
		// A trusted proxy names the client; the rightmost entry is the one it saw.
		{"10.1.2.3:4000", map[string]string{"X-Forwarded-For": "198.51.100.7"}, "198.51.100.7"},
		// A chain of trusted proxies: the first address that is not one of them.
		{"10.1.2.3:4000", map[string]string{"X-Forwarded-For": "198.51.100.7, 10.9.9.9"}, "198.51.100.7"},
		// A client that sends the header itself does not choose its key: the
		// proxy appended the address it saw, and that one counts.
		{"10.1.2.3:4000", map[string]string{"X-Forwarded-For": "1.2.3.4, 198.51.100.7"}, "198.51.100.7"},
		// A trusted proxy without the header is the client.
		{"10.1.2.3:4000", nil, "10.1.2.3"},
		// A bare address in the list is one host.
		{"192.0.2.10:4000", map[string]string{"X-Forwarded-For": "198.51.100.8"}, "198.51.100.8"},
		// IPv6 works the same way.
		{"[2001:db8::1]:4000", map[string]string{"X-Forwarded-For": "2620:fe::9"}, "2620:fe::9"},
		{"[2001:db8:ffff::9]:4000", nil, "2001:db8:ffff::9"},
	} {
		if got := l.Client(request(c.remote, c.headers)); got != c.want {
			t.Errorf("Client(%s, %v) = %q, want %q", c.remote, c.headers, got, c.want)
		}
	}
	if _, err := New(nil, Config{}, []string{"not a network"}, nil); err == nil {
		t.Fatal("a bad network must be refused")
	}
}

func TestAllowBoundsAClientPerWindow(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	cfg := Config{Window: time.Minute, Login: 2, MCP: 0, API: 100}
	one, err := New(st, cfg, nil, func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	// Two replicas of the same service: one budget, kept in the store.
	two, err := New(st, cfg, nil, func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	allow := func(l *Limiter, scope, key string) error { return l.Allow(ctx, scope, key) }
	if err := allow(one, ScopeLogin, "ip:203.0.113.5"); err != nil {
		t.Fatal(err)
	}
	if err := allow(two, ScopeLogin, "ip:203.0.113.5"); err != nil {
		t.Fatal(err)
	}
	refusal := allow(one, ScopeLogin, "ip:203.0.113.5")
	if refusal == nil || domain.HTTPStatus(refusal) != http.StatusTooManyRequests {
		t.Fatalf("third request: %v, want a 429", refusal)
	}
	if got := RetryAfter(refusal); got != "60" {
		t.Fatalf("Retry-After = %q at the start of the window, want 60", got)
	}
	// Another client, and another scope, have their own budget.
	if err := allow(one, ScopeLogin, "ip:198.51.100.7"); err != nil {
		t.Fatalf("another client: %v", err)
	}
	if err := allow(two, ScopeAPI, "ip:203.0.113.5"); err != nil {
		t.Fatalf("api scope: %v", err)
	}
	// The unlimited scope never counts.
	if err := allow(one, ScopeMCP, "ip:203.0.113.5"); err != nil {
		t.Fatalf("mcp scope: %v", err)
	}
	// Halfway through the window the wait is what is left of it.
	clock = clock.Add(35 * time.Second)
	if got := RetryAfter(allow(two, ScopeLogin, "ip:203.0.113.5")); got != "25" {
		t.Fatalf("Retry-After = %q, want 25", got)
	}
	// The next window brings the budget back by itself.
	clock = clock.Add(25 * time.Second)
	if err := allow(one, ScopeLogin, "ip:203.0.113.5"); err != nil {
		t.Fatalf("next window: %v", err)
	}
	// The pass drops the windows that ended and keeps the live ones.
	clock = clock.Add(2 * time.Minute)
	// Every row is from a window that ended by now: the login rows and the API row.
	n, err := one.Purge(ctx)
	if err != nil || n != 3 {
		t.Fatalf("purge: %v %d, want 3", err, n)
	}
	if clients := two.Clients(ctx); len(clients) != 0 {
		t.Fatalf("clients after purge: %v", clients)
	}
}

func TestKeysAndUnlimited(t *testing.T) {
	if got := Key(&auth.Principal{ConnectionID: "c1"}, "203.0.113.5"); got != "conn:c1" {
		t.Fatalf("key with a connection: %q", got)
	}
	if got := Key(&auth.Principal{UserID: "u1"}, "203.0.113.5"); got != "user:u1" {
		t.Fatalf("key without a connection: %q", got)
	}
	if got := Key(nil, "203.0.113.5"); got != "ip:203.0.113.5" {
		t.Fatalf("key without a principal: %q", got)
	}
	// No limits: no store needed, nothing counted.
	l, err := New(nil, Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Allow(context.Background(), ScopeLogin, "ip:1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if n, err := l.Purge(context.Background()); err != nil || n != 0 {
		t.Fatalf("purge without limits: %v %d", err, n)
	}
}
