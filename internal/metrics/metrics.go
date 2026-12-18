// Package metrics is the service's Prometheus surface: the build queue as
// the database sees it, read at scrape time so every replica shows the same
// numbers, and what each replica did itself — renders by outcome and
// duration, published page sizes, responses by surface and status code. The
// labels are fixed vocabularies: no user, artifact, build or token ever
// becomes a label.
package metrics

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// QueueState is the build queue as the metadata store counts it.
type QueueState struct {
	Queued, Running float64
	// OldestQueuedAge is the age of the oldest queued build in seconds; zero
	// when nothing waits.
	OldestQueuedAge float64
}

// scrapeTimeout bounds the queue queries of one scrape.
const scrapeTimeout = 5 * time.Second

// Surfaces of the HTTP handler, the only values the surface label takes.
const (
	SurfaceAPI    = "api"
	SurfaceMCP    = "mcp"
	SurfaceReader = "reader"
	SurfaceWeb    = "web"
	SurfaceOther  = "other"
)

// Recorder holds the service's own metrics. A nil Recorder does nothing: it is
// the Observer a deployment without metrics gets.
type Recorder struct {
	queue     func(context.Context) (QueueState, error)
	reg       *prometheus.Registry
	renders   *prometheus.CounterVec
	duration  *prometheus.HistogramVec
	pages     prometheus.Histogram
	responses *prometheus.CounterVec
	clients   func(context.Context) map[string]int64
	limited   *prometheus.GaugeVec
	// limitErrors is the counter of uncounted requests, read at scrape.
	limitErrors func() int64
	uncounted   prometheus.Gauge
}

// New builds a recorder; queue and clients are read at every scrape and may be
// nil: the queue gauges are then NaN, the client count absent. limitErrors is
// the number of requests the rate limiter could not count; nil means none.
func New(queue func(context.Context) (QueueState, error), clients func(context.Context) map[string]int64, limitErrors func() int64) *Recorder {
	r := &Recorder{queue: queue, reg: prometheus.NewRegistry()}
	r.clients = clients
	if r.clients == nil {
		r.clients = func(context.Context) map[string]int64 { return nil }
	}
	r.reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	r.renders = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "aifolio_renders_total", Help: "Finished builds by outcome: succeeded, failed or cancelled.",
	}, []string{"outcome"})
	r.duration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "aifolio_render_duration_seconds", Help: "Wall time from the start of a build to its end, by outcome.",
		Buckets: []float64{0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300, 600},
	}, []string{"outcome"})
	r.pages = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "aifolio_published_page_bytes", Help: "Size of a page as published: a rendered result or an html artifact.",
		Buckets: []float64{1e5, 2.5e5, 5e5, 1e6, 2.5e6, 5e6, 7.5e6, 1e7, 1.25e7, 1.5e7, 2e7, 5e7},
	})
	r.responses = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "aifolio_http_responses_total",
		Help: "Responses by surface and status code: 401 and 403 are access denials, 5xx internal errors.",
	}, []string{"surface", "code"})
	r.limitErrors = limitErrors
	if limitErrors == nil {
		r.limitErrors = func() int64 { return 0 }
	}
	r.limited = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "aifolio_ratelimit_clients", Help: "Clients the rate limiter counts, per scope: behind a proxy, a count that stays at one means the proxy is not trusted and everybody shares one budget.",
	}, []string{"scope"})
	r.uncounted = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "aifolio_ratelimit_errors_total", Help: "Requests that went through uncounted because the counter could not be written; the limiter is not limiting while this grows.",
	})
	r.reg.MustRegister(r.renders, r.duration, r.pages, r.responses, r.limited, r.uncounted,
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "aifolio_builds_queued", Help: "Builds waiting for a worker, as the metadata store counts them."}, func() float64 { return r.read().Queued }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "aifolio_builds_running", Help: "Builds a worker has claimed, as the metadata store counts them."}, func() float64 { return r.read().Running }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "aifolio_queue_oldest_queued_age_seconds", Help: "Age of the oldest queued build; 0 when the queue is empty."}, func() float64 { return r.read().OldestQueuedAge }),
	)
	return r
}

// read queries the queue once per scrape; a failed or absent query is NaN.
func (r *Recorder) read() QueueState {
	if r.queue == nil {
		return QueueState{Queued: math.NaN(), Running: math.NaN(), OldestQueuedAge: math.NaN()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	state, err := r.queue(ctx)
	if err != nil {
		return QueueState{Queued: math.NaN(), Running: math.NaN(), OldestQueuedAge: math.NaN()}
	}
	return state
}

// RenderDone records a finished build: its outcome and how long it ran.
func (r *Recorder) RenderDone(outcome string, took time.Duration) {
	if r == nil {
		return
	}
	r.renders.WithLabelValues(outcome).Inc()
	r.duration.WithLabelValues(outcome).Observe(took.Seconds())
}

// Published records the size of a page that became public.
func (r *Recorder) Published(size int64) {
	if r == nil {
		return
	}
	r.pages.Observe(float64(size))
}

// ObserveHTTP counts one response of a surface with a status code.
func (r *Recorder) ObserveHTTP(surface string, code int) {
	if r == nil {
		return
	}
	r.responses.WithLabelValues(surface, strconv.Itoa(code)).Inc()
}

// readClients refreshes the client gauges at scrape time.
func (r *Recorder) readClients() {
	r.uncounted.Set(float64(r.limitErrors()))
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	for scope, n := range r.clients(ctx) {
		r.limited.WithLabelValues(scope).Set(float64(n))
	}
}

// Handler serves the exposition format.
func (r *Recorder) Handler() http.Handler {
	inner := promhttp.HandlerFor(r.reg, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.readClients()
		inner.ServeHTTP(w, req)
	})
}

// Surface names the part of the handler a path belongs to.
func Surface(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/"):
		return SurfaceAPI
	case path == "/mcp" || strings.HasPrefix(path, "/mcp/"):
		return SurfaceMCP
	case strings.HasPrefix(path, "/d/"):
		return SurfaceReader
	case strings.HasPrefix(path, "/dashboard"), strings.HasPrefix(path, "/login"), path == "/logout", path == "/":
		return SurfaceWeb
	}
	return SurfaceOther
}

// Middleware counts every response by surface and status code. The wrapper
// keeps the interfaces the handlers need — flushing for the MCP stream,
// unwrapping for http.ResponseController — so wrapping changes nothing for them.
func (r *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rec := &countingWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, req)
		r.ObserveHTTP(Surface(req.URL.Path), rec.code)
	})
}

type countingWriter struct {
	http.ResponseWriter
	code    int
	written bool
}

func (c *countingWriter) WriteHeader(code int) {
	if !c.written {
		c.code = code
		c.written = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *countingWriter) Write(b []byte) (int, error) {
	c.written = true
	return c.ResponseWriter.Write(b)
}

// Flush lets a streaming handler push bytes as they come.
func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap gives http.ResponseController access to the real writer.
func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }
