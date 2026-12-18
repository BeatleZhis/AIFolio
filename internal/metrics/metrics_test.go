package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func scrape(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape: %d", rec.Code)
	}
	return rec.Body.String()
}

func mustContain(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want+"\n") && !strings.Contains(body, want+" ") {
			t.Fatalf("metrics lack %q:\n%s", want, body)
		}
	}
}

func TestRecorderExposesTheServiceMetrics(t *testing.T) {
	state := QueueState{Queued: 2, Running: 1, OldestQueuedAge: 42}
	r := New(func(context.Context) (QueueState, error) { return state, nil }, nil, nil)
	r.RenderDone("succeeded", 3*time.Second)
	r.RenderDone("failed", 90*time.Second)
	r.Published(123456)
	r.ObserveHTTP(SurfaceMCP, 401)
	r.ObserveHTTP(SurfaceMCP, 401)
	r.ObserveHTTP(SurfaceAPI, 500)
	body := scrape(t, r.Handler())
	mustContain(t, body,
		`aifolio_renders_total{outcome="succeeded"} 1`,
		`aifolio_renders_total{outcome="failed"} 1`,
		`aifolio_render_duration_seconds_count{outcome="succeeded"} 1`,
		`aifolio_render_duration_seconds_sum{outcome="succeeded"} 3`,
		`aifolio_render_duration_seconds_bucket{outcome="failed",le="120"} 1`,
		`aifolio_published_page_bytes_count 1`,
		`aifolio_published_page_bytes_sum 123456`,
		`aifolio_http_responses_total{code="401",surface="mcp"} 2`,
		`aifolio_http_responses_total{code="500",surface="api"} 1`,
		`aifolio_builds_queued 2`,
		`aifolio_builds_running 1`,
		`aifolio_queue_oldest_queued_age_seconds 42`,
		`go_goroutines`)
	// The queue is read at every scrape, not cached.
	state.Queued = 7
	if body = scrape(t, r.Handler()); !strings.Contains(body, "aifolio_builds_queued 7") {
		t.Fatalf("the queue gauge did not follow the store:\n%s", body)
	}
	// Only fixed vocabularies become labels: never an identifier.
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "aifolio_") && strings.Contains(line, "{") {
			for _, label := range []string{"user", "artifact", "build=", "token", "key", "email"} {
				if strings.Contains(line, label) {
					t.Fatalf("an identifier became a label: %s", line)
				}
			}
		}
	}
}

func TestRecorderWithoutQueueOrFailingQuery(t *testing.T) {
	r := New(nil, nil, nil)
	body := scrape(t, r.Handler())
	if !strings.Contains(body, "aifolio_builds_queued NaN") {
		t.Fatalf("without a queue query the gauge is NaN:\n%s", body)
	}
	r = New(func(context.Context) (QueueState, error) { return QueueState{}, errors.New("down") }, nil, nil)
	if body = scrape(t, r.Handler()); !strings.Contains(body, "aifolio_builds_running NaN") {
		t.Fatalf("a failed query is NaN, not a stale number:\n%s", body)
	}
	// A nil recorder is the Observer of a deployment without metrics.
	var none *Recorder
	none.RenderDone("succeeded", time.Second)
	none.Published(1)
	none.ObserveHTTP(SurfaceWeb, 200)
}

func TestSurface(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/artifacts": SurfaceAPI, "/api/v1/builds/x": SurfaceAPI,
		"/mcp": SurfaceMCP, "/mcp/": SurfaceMCP,
		"/d/abc/": SurfaceReader, "/dashboard": SurfaceWeb, "/dashboard/artifacts/x": SurfaceWeb,
		"/login": SurfaceWeb, "/login/ldap": SurfaceWeb, "/logout": SurfaceWeb, "/": SurfaceWeb,
		"/metrics": SurfaceOther, "/healthz": SurfaceOther, "/internal/builds/x/source": SurfaceOther, "/favicon.ico": SurfaceOther,
	} {
		if got := Surface(path); got != want {
			t.Errorf("Surface(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestMiddlewareCountsEveryResponse(t *testing.T) {
	r := New(nil, nil, nil)
	h := r.Middleware(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/boom":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/mcp/stream":
			// Streaming: flushed chunks, no explicit status.
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("chunk"))
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("ResponseController cannot reach the writer: %v", err)
			}
		case "/login":
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	body := scrape(t, r.Handler())
	for _, path := range []string{"/api/boom", "/mcp/stream", "/login", "/healthz"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	body = scrape(t, r.Handler())
	mustContain(t, body,
		`aifolio_http_responses_total{code="500",surface="api"} 1`,
		`aifolio_http_responses_total{code="200",surface="mcp"} 1`,
		`aifolio_http_responses_total{code="401",surface="web"} 1`,
		`aifolio_http_responses_total{code="200",surface="other"} 1`)
	// A second WriteHeader does not overwrite the code the client got.
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/login", nil))
	body = scrape(t, r.Handler())
	mustContain(t, body, `aifolio_http_responses_total{code="401",surface="web"} 2`)
}
