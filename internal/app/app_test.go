package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/BeatleZhis/AIFolio/internal/auth/password"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
	"github.com/BeatleZhis/AIFolio/internal/worker"
)

// fakeQuarto stands in for Quarto: it fails unless the service wrote its
// configuration and echoes the document into the page.
const fakeQuarto = "#!/bin/sh\n[ -f _quarto.yml ] || exit 3\n" +
	"grep -q FAIL-RENDER index.qmd && exit 4\n" +
	"{ printf '<!DOCTYPE html><html><head><title>index</title></head><body><main class=\"content\">'; cat index.qmd; printf '</main></body></html>'; } > index.html\n"

type harness struct {
	t      *testing.T
	app    *App
	worker *worker.Worker
	server *httptest.Server
	client *http.Client
	token  string
	user   *domain.User
}

// newHarness builds the default end-to-end harness.
func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith lets a test adjust the configuration before the app opens.
func newHarnessWith(t *testing.T, mutate func(*config.Config)) *harness {
	t.Helper()
	return newHarnessClock(t, mutate, nil)
}

// newHarnessClock is newHarnessWith with the service clock replaced: tests of
// windowed behaviour (rate limits) must not depend on where the wall clock
// sits inside the window — one run crossed a minute boundary mid-test.
func newHarnessClock(t *testing.T, mutate func(*config.Config), now func() time.Time) *harness {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "quarto")
	if err := os.WriteFile(bin, []byte(fakeQuarto), 0o750); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		PublicBaseURL:  "http://aifolio.test",
		PublicHosts:    []string{"read.aifolio.test"},
		TransferSecret: strings.Repeat("t", 32),
		Meta:           config.MetaConfig{Driver: "sqlite", SQLitePath: filepath.Join(dir, "meta.db")},
		Blob:           config.BlobConfig{Driver: "disk", DiskDir: filepath.Join(dir, "blobs"), InlineMax: 4096},
		Limits: domain.Limits{MaxSourceBytes: 1 << 20, MaxHTMLBytes: 1 << 20, MaxQueued: 20, MaxArtifactsPerUser: 200,
			MaxBytesPerUser: 64 << 20, MaxVersionsPerArtifact: 10, RetryAfter: 30 * time.Second},
		Build: config.BuildConfig{Executor: "local", QuartoBin: bin, MaxRunning: 2, RenderTimeout: 30 * time.Second,
			TotalDeadline: 5 * time.Minute, PollInterval: 20 * time.Millisecond, StagingTTL: time.Minute},
		Retention: config.RetentionConfig{Interval: time.Hour, FailedBuilds: 7 * 24 * time.Hour, ClosedArtifacts: 30 * 24 * time.Hour, OrphanGrace: time.Hour},
		Auth:      config.AuthConfig{SessionSecret: strings.Repeat("s", 32), SessionTTL: time.Hour},
	}
	if mutate != nil {
		mutate(cfg)
	}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	ctx := context.Background()
	a, err := Open(ctx, Options{Cfg: cfg, Version: "test", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	user, err := a.Accounts.CreateUser(ctx, "alice@example.com", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := a.Accounts.CreatePAT(ctx, user.ID, "codex", 24*time.Hour, "cli")
	if err != nil {
		t.Fatal(err)
	}
	wk, err := a.Worker()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(a.Handler(func() error { return wk.Ready(ctx, time.Minute) }))
	t.Cleanup(server.Close)
	client := server.Client()
	// Redirects are part of the contract under test: stop at the first answer.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &harness{t: t, app: a, worker: wk, server: server, client: client, token: token, user: user}
}

// do sends a request and returns the status, the body and the response headers.
func (h *harness) do(method, p, token string, body any, headers map[string]string) (int, http.Header, string) {
	h.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			h.t.Fatal(err)
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, h.server.URL+p, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(data)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolResult struct {
	IsError           bool            `json:"isError"`
	Content           []rpcContent    `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
}

type rpcContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// tool calls an MCP tool and decodes its result.
func (h *harness) tool(name string, args any) (toolResult, *rpcError) {
	h.t.Helper()
	params := map[string]any{"name": name, "arguments": args}
	if args == nil {
		params["arguments"] = map[string]string{}
	}
	status, _, body := h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params}, nil)
	if status != http.StatusOK {
		h.t.Fatalf("tools/call %s: status %d: %s", name, status, body)
	}
	var env struct {
		Result toolResult `json:"result"`
		Error  *rpcError  `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		h.t.Fatalf("bad rpc body %s: %v", body, err)
	}
	return env.Result, env.Error
}

func (h *harness) publishArgs(key, content string) map[string]any {
	return map[string]any{"content": content, "format": "markdown", "idempotency_key": key, "wait_seconds": 0}
}

type published struct {
	Artifact artifacts.ArtifactInfo `json:"artifact"`
	Build    artifacts.BuildInfo    `json:"build"`
	Reused   bool                   `json:"reused"`
}

func (h *harness) decode(res toolResult) published {
	h.t.Helper()
	var out published
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		h.t.Fatalf("structured content %s: %v", res.StructuredContent, err)
	}
	return out
}

func (h *harness) text(res toolResult) string {
	h.t.Helper()
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

// settle ticks the worker until the build reaches a terminal state.
func (h *harness) settle(buildID string) artifacts.BuildInfo {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := h.app.Svc.BuildStatus(context.Background(), buildID)
		if err != nil {
			h.t.Fatal(err)
		}
		if info.Status.Terminal() {
			return info
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("build %s still %s", buildID, info.Status)
		}
		if err := h.worker.Tick(context.Background()); err != nil {
			h.t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEndToEnd(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	t.Run("mcp requires a token", func(t *testing.T) {
		h.t = t
		status, hdr, _ := h.do("POST", "/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
		if status != http.StatusUnauthorized || !strings.Contains(hdr.Get("WWW-Authenticate"), "Bearer") {
			t.Fatalf("status %d, challenge %q", status, hdr.Get("WWW-Authenticate"))
		}
		if status, _, _ := h.do("POST", "/mcp", "afp_bogus_bogus_bogus_bogus", "{}", nil); status != http.StatusUnauthorized {
			t.Fatalf("a bad token must be rejected, got %d", status)
		}
		if status, _, _ := h.do("GET", "/api/v1/artifacts", "", nil, nil); status != http.StatusUnauthorized {
			t.Fatalf("api without token: %d", status)
		}
	})

	t.Run("tool catalogue", func(t *testing.T) {
		h.t = t
		_, _, body := h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil)
		for _, name := range []string{`"name":"publish_artifact"`, `"name":"update_artifact"`, `"name":"get_artifact"`, `"name":"list_artifacts"`, `"name":"get_build"`, `"name":"whoami"`} {
			if !strings.Contains(body, name) {
				t.Errorf("tools/list lacks %s: %s", name, body)
			}
		}
		for _, forbidden := range []string{`"name":"delete_artifact"`, `"name":"share_artifact"`} {
			if strings.Contains(body, forbidden) {
				t.Errorf("the MCP surface must not expose %s", forbidden)
			}
		}
		res, rpcErr := h.tool("whoami", nil)
		if rpcErr != nil || res.IsError || !strings.Contains(string(res.StructuredContent), "alice@example.com") {
			t.Fatalf("whoami: %v %s", rpcErr, res.StructuredContent)
		}
		_, _, body = h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "prompts/list"}, nil)
		if !strings.Contains(body, "upload_large_artifact") {
			t.Fatalf("prompts/list: %s", body)
		}
	})

	var first published
	t.Run("publish renders asynchronously", func(t *testing.T) {
		h.t = t
		res, rpcErr := h.tool("publish_artifact", h.publishArgs("k1", "# First\n"))
		if rpcErr != nil || res.IsError {
			t.Fatalf("publish: %v %s", rpcErr, h.text(res))
		}
		first = h.decode(res)
		if first.Build.Status != domain.BuildQueued || first.Artifact.Published || first.Reused {
			t.Fatalf("fresh publish: %+v", first)
		}
		if !strings.HasPrefix(first.Artifact.URL, "http://read.aifolio.test/d/") || first.Artifact.Title != "Untitled" {
			t.Fatalf("artifact view: %+v", first.Artifact)
		}
		if status, _, _ := h.do("GET", strings.TrimPrefix(first.Artifact.URL, "http://read.aifolio.test"), "", nil, nil); status != http.StatusNotFound {
			t.Fatalf("an unpublished artifact must not be readable: %d", status)
		}
		done := h.settle(first.Build.BuildID)
		if done.Status != domain.BuildSucceeded || !done.Published {
			t.Fatalf("build: %+v", done)
		}
	})

	t.Run("reader serves the page in a sandbox", func(t *testing.T) {
		h.t = t
		p := strings.TrimPrefix(first.Artifact.URL, "http://read.aifolio.test")
		status, hdr, body := h.do("GET", p, "", nil, nil)
		if status != http.StatusOK || !strings.Contains(body, "# First") || !strings.Contains(body, "Object.defineProperty(window, name") {
			t.Fatalf("reader: %d %q", status, body)
		}
		csp := hdr.Get("Content-Security-Policy")
		if !strings.Contains(csp, "sandbox allow-scripts") || !strings.Contains(csp, "connect-src 'none'") || hdr.Get("X-Robots-Tag") == "" {
			t.Fatalf("reader headers: %v", hdr)
		}
		if hdr.Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("content type %q", hdr.Get("Content-Type"))
		}
		if status, _, _ := h.do("GET", p, "", nil, map[string]string{"If-None-Match": hdr.Get("ETag")}); status != http.StatusNotModified {
			t.Fatalf("etag revalidation: %d", status)
		}
		if status, _, _ := h.do("GET", "/d/"+domain.NewID()+"/", "", nil, nil); status != http.StatusNotFound {
			t.Fatalf("unknown id: %d", status)
		}
	})

	t.Run("idempotency", func(t *testing.T) {
		h.t = t
		res, _ := h.tool("publish_artifact", h.publishArgs("k1", "# First\n"))
		again := h.decode(res)
		if res.IsError || !again.Reused || again.Build.BuildID != first.Build.BuildID {
			t.Fatalf("replay: %s", res.StructuredContent)
		}
		res, _ = h.tool("publish_artifact", h.publishArgs("k1", "# Different\n"))
		if !res.IsError || !strings.HasPrefix(h.text(res), "conflict:") {
			t.Fatalf("key reuse with another body must conflict: %s", h.text(res))
		}
		res, _ = h.tool("publish_artifact", map[string]any{"content": "x", "format": "markdown", "wait_seconds": 0})
		if !res.IsError || !strings.Contains(h.text(res), "idempotency_key") {
			t.Fatalf("a missing key is refused before the handler: %s", h.text(res))
		}
		// The schema is the instruction a model reads before calling: what the
		// service refuses without is listed as required there. A blind agent once
		// lost an update because the key was mandatory in the service and
		// optional in the schema.
		status, _, body := h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil)
		var listed struct {
			Result struct {
				Tools []struct {
					Name   string         `json:"name"`
					Schema map[string]any `json:"inputSchema"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(body), &listed); err != nil || status != http.StatusOK {
			t.Fatalf("tools/list: %d %v", status, err)
		}
		seen := 0
		for _, tool := range listed.Result.Tools {
			if tool.Name != "publish_artifact" && tool.Name != "update_artifact" {
				continue
			}
			seen++
			for _, r := range tool.Schema["required"].([]any) {
				if r == "idempotency_key" {
					goto next
				}
			}
			t.Fatalf("%s: the schema must list idempotency_key as required: %v", tool.Name, tool.Schema["required"])
		next:
		}
		if seen != 2 {
			t.Fatalf("both publishing tools must be listed, saw %d", seen)
		}
	})

	t.Run("update keeps the link and conflicts on a stale version", func(t *testing.T) {
		h.t = t
		res, _ := h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "content": "# v2 wrong\n", "base_version": 99, "idempotency_key": "k2", "wait_seconds": 0})
		if !res.IsError || !strings.HasPrefix(h.text(res), "version_conflict:") || !strings.Contains(h.text(res), "1") {
			t.Fatalf("stale version: %s", h.text(res))
		}
		res, rpcErr := h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "content": "# v2\n", "idempotency_key": "k2"})
		// The SDK validates arguments against the tool's input schema first.
		if rpcErr != nil || !res.IsError || !strings.Contains(h.text(res), "base_version") {
			t.Fatalf("a missing base_version must be rejected by the input schema: %v %s", rpcErr, h.text(res))
		}
		res, rpcErr = h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "content": "# v2\n", "base_version": 1, "idempotency_key": "k2", "title": "Renamed", "wait_seconds": 0})
		if rpcErr != nil || res.IsError {
			t.Fatalf("update: %v %s", rpcErr, h.text(res))
		}
		upd := h.decode(res)
		if upd.Artifact.Version != 2 || upd.Artifact.Title != "Renamed" || upd.Build.Status != domain.BuildQueued {
			t.Fatalf("update view: %+v", upd)
		}
		// Until the new revision renders, readers still get the previous page.
		if _, _, body := h.do("GET", strings.TrimPrefix(first.Artifact.URL, "http://read.aifolio.test"), "", nil, nil); !strings.Contains(body, "# First") {
			t.Fatalf("previous page must stay live: %q", body)
		}
		if done := h.settle(upd.Build.BuildID); done.Status != domain.BuildSucceeded || !done.Published {
			t.Fatalf("update build: %+v", done)
		}
		if _, _, body := h.do("GET", strings.TrimPrefix(first.Artifact.URL, "http://read.aifolio.test"), "", nil, nil); !strings.Contains(body, "# v2") {
			t.Fatalf("new page: %q", body)
		}
	})

	t.Run("a superseded revision is cancelled, a failed render changes nothing", func(t *testing.T) {
		h.t = t
		res, _ := h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "content": "# A\n", "base_version": 2, "idempotency_key": "k3", "wait_seconds": 0})
		a := h.decode(res)
		res, _ = h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "content": "# B\n", "base_version": 3, "idempotency_key": "k4", "wait_seconds": 0})
		b := h.decode(res)
		if res.IsError || a.Build.Status != domain.BuildQueued || b.Build.Status != domain.BuildQueued {
			t.Fatalf("two queued revisions: %+v %+v", a.Build, b.Build)
		}
		if got := h.settle(a.Build.BuildID); got.Status != domain.BuildCancelled {
			t.Fatalf("superseded build must be cancelled: %+v", got)
		}
		if got := h.settle(b.Build.BuildID); got.Status != domain.BuildSucceeded || !got.Published {
			t.Fatalf("newest revision must publish: %+v", got)
		}
		// An executable cell is rejected before it can ever reach the renderer.
		res, _ = h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "content": "```{python}\n1+1\n```", "base_version": 4, "idempotency_key": "k5"})
		if !res.IsError || !strings.Contains(h.text(res), "executable code cells") {
			t.Fatalf("unsafe source: %s", h.text(res))
		}
		if _, _, body := h.do("GET", strings.TrimPrefix(first.Artifact.URL, "http://read.aifolio.test"), "", nil, nil); !strings.Contains(body, "# B") {
			t.Fatalf("rejected revision must not change the page: %q", body)
		}
	})

	t.Run("html is published at once", func(t *testing.T) {
		h.t = t
		res, _ := h.tool("publish_artifact", map[string]any{"format": "html", "idempotency_key": "h1", "title": "Raw page",
			"content": "<!DOCTYPE html><html><head><title>x</title></head><body><p>Raw</p></body></html>"})
		if res.IsError {
			t.Fatalf("html publish: %s", h.text(res))
		}
		page := h.decode(res)
		if page.Build.Status != domain.BuildSucceeded || !page.Artifact.Published || page.Artifact.Title != "Raw page" {
			t.Fatalf("html publish: %+v", page)
		}
		if status, _, body := h.do("GET", strings.TrimPrefix(page.Artifact.URL, "http://read.aifolio.test"), "", nil, nil); status != 200 || !strings.Contains(body, "<p>Raw</p>") {
			t.Fatalf("raw page: %d %q", status, body)
		}
		res, _ = h.tool("publish_artifact", map[string]any{"format": "html", "idempotency_key": "h2", "content": "<html><head></head><body><iframe src=\"https://evil\"></iframe></body></html>"})
		if !res.IsError || !strings.HasPrefix(h.text(res), "invalid:") {
			t.Fatalf("framed html must be rejected: %s", h.text(res))
		}
	})

	t.Run("listing and reading over MCP", func(t *testing.T) {
		h.t = t
		res, _ := h.tool("list_artifacts", nil)
		var listing struct {
			Artifacts []artifacts.ArtifactInfo `json:"artifacts"`
		}
		if err := json.Unmarshal(res.StructuredContent, &listing); err != nil || res.IsError || len(listing.Artifacts) != 2 {
			t.Fatalf("list: %v isError=%v count=%d", err, res.IsError, len(listing.Artifacts))
		}
		res, _ = h.tool("get_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "include_content": true})
		if res.IsError || !strings.Contains(string(res.StructuredContent), "# B") || !strings.Contains(string(res.StructuredContent), `"version":4`) {
			t.Fatalf("get_artifact: %s", res.StructuredContent)
		}
		res, _ = h.tool("get_build", map[string]any{"build_id": first.Build.BuildID})
		if res.IsError || !strings.Contains(string(res.StructuredContent), `"status":"succeeded"`) {
			t.Fatalf("get_build: %s", res.StructuredContent)
		}
	})

	t.Run("http api mirrors the tools", func(t *testing.T) {
		h.t = t
		status, _, body := h.do("POST", "/api/v1/artifacts", h.token, map[string]any{"content": "# Via HTTP\n", "format": "markdown", "idempotency_key": "http1"}, nil)
		if status != http.StatusAccepted || !strings.Contains(body, `"status":"queued"`) {
			t.Fatalf("http publish: %d %s", status, body)
		}
		var resp struct{ Build artifacts.BuildInfo }
		if err := json.Unmarshal([]byte(body), &resp); err != nil {
			t.Fatal(err)
		}
		if status, _, body := h.do("POST", "/api/v1/artifacts", h.token, map[string]any{"content": "x", "format": "markdown"}, nil); status != http.StatusUnprocessableEntity {
			t.Fatalf("a publish without an idempotency key must be 422: %d %s", status, body)
		}
		if status, _, _ := h.do("POST", "/api/v1/artifacts", h.token, map[string]any{"content": "# Via HTTP\n", "format": "markdown", "idempotency_key": "http1"}, nil); status != http.StatusOK {
			t.Fatalf("a replay over HTTP must be 200: %d", status)
		}
		status, hdr, body := h.do("GET", "/api/v1/artifacts", h.token, nil, nil)
		if status != http.StatusOK || !strings.Contains(body, resp.Build.ArtifactID) {
			t.Fatalf("http list must include the new artifact: %d %s", status, body)
		}
		id := resp.Build.ArtifactID
		status, _, body = h.do("GET", "/api/v1/artifacts/"+id, h.token, nil, nil)
		if status != http.StatusOK || !strings.Contains(body, `"version":1`) {
			t.Fatalf("http get: %d %s", status, body)
		}
		status, _, body = h.do("PUT", "/api/v1/artifacts/"+id, h.token, map[string]any{"content": "# HTTP v2\n", "idempotency_key": "http2"}, nil)
		if status != http.StatusPreconditionRequired {
			t.Fatalf("update without If-Match must be 428: %d %s", status, body)
		}
		status, _, body = h.do("PUT", "/api/v1/artifacts/"+id, h.token, map[string]any{"content": "# HTTP v2\n", "idempotency_key": "http2"}, map[string]string{"Idempotency-Key": "http2", "If-Match": `"7"`})
		if status != http.StatusPreconditionFailed {
			t.Fatalf("stale If-Match must be 412: %d %s", status, body)
		}
		status, _, body = h.do("PUT", "/api/v1/artifacts/"+id, h.token, map[string]any{"content": "# HTTP v2\n", "idempotency_key": "http2"}, map[string]string{"If-Match": `"1"`})
		if status != http.StatusAccepted || !strings.Contains(body, `"version":2`) {
			t.Fatalf("update with If-Match: %d %s", status, body)
		}
		status, _, body = h.do("GET", "/api/v1/builds/"+resp.Build.BuildID, h.token, nil, nil)
		if status != http.StatusOK || !strings.Contains(body, "queued") {
			t.Fatalf("http build: %d %s", status, body)
		}
		_ = hdr
	})

	t.Run("transfer endpoints want a build capability", func(t *testing.T) {
		h.t = t
		p := "/internal/builds/" + first.Build.BuildID + "/source"
		for _, token := range []string{"", h.token, strings.Repeat("0", 64)} {
			if status, _, _ := h.do("GET", p, token, nil, nil); status != http.StatusUnauthorized {
				t.Fatalf("capability %q: %d", token, status)
			}
		}
		capability := h.app.Svc.Capability(first.Build.BuildID)
		if status, _, _ := h.do("GET", p, capability, nil, nil); status != http.StatusGone {
			t.Fatalf("a finished build's capability must be expired: %d", status)
		}
	})

	t.Run("dashboard, login and public host guard", func(t *testing.T) {
		h.t = t
		status, hdr, _ := h.do("GET", "/dashboard", "", nil, nil)
		if status != http.StatusSeeOther || hdr.Get("Location") != "/login" {
			t.Fatalf("dashboard without a session: %d %q", status, hdr.Get("Location"))
		}
		if status, _, body := h.do("GET", "/login", "", nil, nil); status != http.StatusOK || !strings.Contains(body, "Вход") {
			t.Fatalf("login page: %d %s", status, body)
		}
		if status, _, _ := h.do("POST", "/dashboard/connections", "", map[string]string{"label": "x"}, nil); status != http.StatusSeeOther {
			t.Fatalf("csrf-protected post without a session: %d", status)
		}
		// The same account sees its artifacts through every credential it holds.
		p := &auth.Principal{UserID: h.user.ID}
		if _, err := h.app.Svc.ListArtifacts(ctx, p, 10, 0); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "http://read.aifolio.test/dashboard", nil)
		rec := httptest.NewRecorder()
		h.server.Config.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("the public host must not serve the dashboard: %d", rec.Code)
		}
		req = httptest.NewRequest("GET", "http://read.aifolio.test/d/"+domain.NewID()+"/", nil)
		rec = httptest.NewRecorder()
		h.server.Config.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("the public host must serve the reader: %d", rec.Code)
		}
		for _, p := range []string{"/healthz", "/readyz"} {
			if status, _, _ := h.do("GET", p, "", nil, nil); status != http.StatusOK {
				t.Fatalf("%s: %d", p, status)
			}
		}
		if status, _, _ := h.do("GET", "/.well-known/oauth-protected-resource/mcp", "", nil, nil); status != http.StatusOK {
			t.Fatalf("resource metadata: %d", status)
		}
	})
}

// A deployment that renders in-process needs no transfer secret: nothing
// leaves the process. The HTTP transfer endpoints still refuse every token
// when no secret is configured, including one minted over an empty key.
func TestInProcessRenderNeedsNoTransferSecret(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) { c.TransferSecret = "" })
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("no-secret", "# Without a secret\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	buildID := out.Build.BuildID

	mac := hmac.New(sha256.New, nil) // the empty key an attacker would assume
	mac.Write([]byte("build:" + buildID))
	status, _, body := h.do("GET", "/internal/builds/"+buildID+"/source", hex.EncodeToString(mac.Sum(nil)), nil, nil)
	if status != http.StatusUnauthorized {
		h.t.Fatalf("a capability minted over an empty key: status %d, want 401: %s", status, body)
	}
	if got := h.settle(buildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build %s: %s (%s)", buildID, got.Status, got.Error)
	}
	status, _, body = h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, nil)
	if status != http.StatusOK || !strings.Contains(body, "<html") {
		h.t.Fatalf("reader: status %d, want 200 with a page: %.200s", status, body)
	}
}

// Minting the first token is the bootstrap: the account appears with the
// welcome document queued, and an existing account is returned as it is.
func TestEnsureAccountBootstraps(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u, created, err := h.app.EnsureAccount(ctx, "Bob@Example.com", "")
	if err != nil || !created {
		h.t.Fatalf("first call: created=%v err=%v", created, err)
	}
	if u.Email != "bob@example.com" {
		h.t.Fatalf("email was not normalized: %q", u.Email)
	}
	p := &auth.Principal{UserID: u.ID, Kind: auth.KindHuman}
	list, err := h.app.Svc.ListArtifacts(ctx, p, 10, 0)
	if err != nil || len(list) != 1 || list[0].Title != "Знакомство с AIFolio" {
		h.t.Fatalf("the new account's artifacts: %v (len %d), err=%v", titles(list), len(list), err)
	}
	again, created, err := h.app.EnsureAccount(ctx, u.ID, "")
	if err != nil || created || again.ID != u.ID {
		h.t.Fatalf("second call: created=%v err=%v id=%s", created, err, again.ID)
	}
	if list, err = h.app.Svc.ListArtifacts(ctx, p, 10, 0); err != nil || len(list) != 1 {
		h.t.Fatalf("an existing account must not be onboarded twice: len %d, err=%v", len(list), err)
	}
	if _, _, err := h.app.EnsureAccount(ctx, "not-an-email", ""); err == nil {
		h.t.Fatal("an invalid email must be refused, not made into an account")
	}
}

func titles(list []artifacts.ArtifactInfo) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Title
	}
	return out
}

// browser returns a client that keeps cookies, as a browser does.
func (h *harness) browser() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// send makes a request with a form body and returns the status, headers and body.
func (h *harness) send(c *http.Client, method, p string, form url.Values) (int, http.Header, string) {
	h.t.Helper()
	var rd io.Reader
	if form != nil {
		rd = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, h.server.URL+p, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(data)
}

// hiddenValue reads a hidden input of a form.
func hiddenValue(body, name string) string {
	m := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]+)"`).FindStringSubmatch(body)
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// Every page the service renders shows the build's version in the header: the
// dashboard and the login page alike (the harness builds with Version "test").
func TestPagesShowTheVersion(t *testing.T) {
	h := newHarness(t)
	if status, _, page := h.do("GET", "/login", "", nil, nil); status != http.StatusOK || !strings.Contains(page, `<span class="version" title="версия сборки">vtest</span>`) {
		t.Fatalf("the login page lacks the version: %d", status)
	}
	b := h.browser()
	rec := httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), h.user.ID)
	b.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	if status, _, page := h.send(b, "GET", "/dashboard", nil); status != http.StatusOK || !strings.Contains(page, `<span class="version" title="версия сборки">vtest</span>`) {
		t.Fatalf("the dashboard lacks the version: %d", status)
	}
	if status, _, page := h.send(b, "GET", "/dashboard/audit", nil); status != http.StatusOK || !strings.Contains(page, "vtest") {
		t.Fatalf("the audit page lacks the version: %d", status)
	}
}

// The dashboard and the login page speak the reader's language: the switch in
// the header sets a cookie and comes back to the same page; without a cookie
// the browser's Accept-Language decides; Russian is the default (#20).
func TestLanguageSwitch(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) { c.Auth.LoginProviders = []string{"password"} })
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("lang", "# Lang\n\nText.\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	h.settle(out.Build.BuildID)
	// Russian by default, English by the browser's preference, no cookie needed.
	if status, _, page := h.do("GET", "/login", "", nil, nil); status != http.StatusOK || !strings.Contains(page, "<html lang=\"ru\">") || !strings.Contains(page, "Пароль") {
		h.t.Fatalf("default login page: %d", status)
	}
	if status, _, page := h.do("GET", "/login", "", nil, map[string]string{"Accept-Language": "en-US,en;q=0.9"}); status != http.StatusOK || !strings.Contains(page, "<html lang=\"en\">") || !strings.Contains(page, "Password") || !strings.Contains(page, "<button>Sign in</button>") || strings.Contains(page, "Войти") {
		h.t.Fatalf("login page in English: %d", status)
	}
	b := h.browser()
	rec := httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), h.user.ID)
	b.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	// The switch returns to the page it was clicked on and remembers the choice.
	req, _ := http.NewRequest("GET", h.server.URL+"/lang?l=en", nil)
	req.Header.Set("Referer", h.server.URL+"/dashboard/connections")
	res2, err := b.Do(req)
	if err != nil || res2.StatusCode != http.StatusSeeOther || res2.Header.Get("Location") != "/dashboard/connections" || res2.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("switch: %v %v", err, res2)
	}
	res2.Body.Close()
	var langCookie *http.Cookie
	for _, c := range b.Jar.Cookies(u(h.server.URL)) {
		if c.Name == "aifolio_lang" {
			langCookie = c
		}
	}
	if langCookie == nil || langCookie.Value != "en" {
		t.Fatalf("the language cookie: %+v", langCookie)
	}
	if raw := res2.Header.Get("Set-Cookie"); !strings.Contains(raw, "HttpOnly") || !strings.Contains(raw, "SameSite=Lax") || !strings.Contains(raw, "Max-Age=") {
		t.Fatalf("the language cookie attributes: %q", raw)
	}
	for path, want := range map[string][]string{
		"/dashboard":             {"<html lang=\"en\">", "My artifacts", "Sign out", "English</a>", "Tokens are on the"},
		"/dashboard/connections": {"New connection", "Create token", "codex"},
		"/dashboard/audit":       {"Audit", "Token created"},
		"/dashboard/artifacts/" + out.Artifact.ArtifactID: {"Revisions", "Public link", "Delete", "Copy"},
	} {
		status, _, page := h.send(b, "GET", path, nil)
		for _, s := range want {
			if status != http.StatusOK || !strings.Contains(page, s) {
				t.Fatalf("%s lacks %q (status %d)", path, s, status)
			}
		}
		if strings.Contains(page, "Аудит") || strings.Contains(page, "Выйти") {
			t.Fatalf("%s still shows Russian after the switch", path)
		}
	}
	// A foreign "back" is ignored; an unknown language means Russian.
	if status, head, _ := h.send(b, "GET", "/lang?l=xx&back=https://evil.example/", nil); status != http.StatusSeeOther || !strings.HasPrefix(head.Get("Location"), "/") || strings.HasPrefix(head.Get("Location"), "//") {
		t.Fatalf("switch with a foreign back: %d %s", status, head.Get("Location"))
	}
	if status, _, page := h.send(b, "GET", "/dashboard", nil); status != http.StatusOK || !strings.Contains(page, "<html lang=\"ru\">") {
		t.Fatalf("an unknown language must fall back to Russian: %d", status)
	}
	// The reader's own decorations follow the browser: the reader host never
	// sees the dashboard's cookie.
	if status, _, page := h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, map[string]string{"Accept-Language": "en-GB"}); status != http.StatusOK || !strings.Contains(page, "Toggle theme") {
		t.Fatalf("the reader page in English: %d", status)
	}
	if status, _, page := h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, nil); status != http.StatusOK || !strings.Contains(page, "Переключить тему") {
		t.Fatalf("the reader page in Russian: %d", status)
	}
}

// One form at a time: profile providers share the slot, and a link switches.
// LDAP asks for the directory username, never for an email.
func TestLoginPageForms(t *testing.T) {
	ldapCfg := config.LDAPConfig{URL: "ldap://127.0.0.1:1", BaseDN: "dc=example,dc=org", BindDN: "uid=svc,dc=example,dc=org", BindPassword: "secret", UserFilter: "(uid=%s)", GroupFilter: "(member=%s)"}
	h := newHarnessWith(t, func(c *config.Config) {
		c.Auth.LoginProviders = []string{"password", "ldap"}
		c.Auth.LDAP = ldapCfg
	})
	status, _, body := h.do("GET", "/login", "", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("login page: %d", status)
	}
	for _, want := range []string{`action="/login/password"`, `name="email"`, `href="/login?form=ldap"`, "Войти через LDAP"} {
		if !strings.Contains(body, want) {
			t.Errorf("default login page lacks %q", want)
		}
	}
	if strings.Contains(body, `action="/login/ldap"`) || strings.Contains(body, `name="username"`) {
		t.Error("the default login page must draw only the password form")
	}
	status, _, body = h.do("GET", "/login?form=ldap", "", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("ldap login page: %d", status)
	}
	for _, want := range []string{`action="/login/ldap"`, `name="username"`, "Имя пользователя", "type=\"text\"", `href="/login?form=password"`, "Войти с паролем"} {
		if !strings.Contains(body, want) {
			t.Errorf("ldap login page lacks %q", want)
		}
	}
	for _, banned := range []string{`name="email"`, `action="/login/password"`, "type=\"email\""} {
		if strings.Contains(body, banned) {
			t.Errorf("ldap login page contains %q", banned)
		}
	}
	b := h.browser()
	// The provider's own address selects its form on the login page.
	if status, head, _ := h.send(b, "GET", "/login/ldap?next=/d/x/", nil); status != http.StatusSeeOther || head.Get("Location") != "/login?form=ldap&next=%2Fd%2Fx%2F" {
		t.Fatalf("GET /login/ldap: %d %s", status, head.Get("Location"))
	}
	// A refused LDAP login returns to the LDAP form, not to a dead-end page.
	_, _, form := h.send(b, "GET", "/login?form=ldap", nil)
	csrf := hiddenValue(form, "_csrf")
	if csrf == "" {
		t.Fatal("ldap form has no csrf token")
	}
	status, _, body = h.send(b, "POST", "/login/ldap", url.Values{"username": {"nobody"}, "password": {"wrong"}, "_csrf": {csrf}})
	if status != http.StatusUnauthorized || !strings.Contains(body, `action="/login/ldap"`) || !strings.Contains(body, `name="username"`) || strings.Contains(body, `name="email"`) {
		t.Fatalf("refused LDAP login: %d", status)
	}
	// With only LDAP enabled the page is the directory form, with no switch.
	hl := newHarnessWith(t, func(c *config.Config) {
		c.Auth.LoginProviders = []string{"ldap"}
		c.Auth.LDAP = ldapCfg
	})
	_, _, body = hl.do("GET", "/login", "", nil, nil)
	for _, want := range []string{`action="/login/ldap"`, `name="username"`, "Имя пользователя"} {
		if !strings.Contains(body, want) {
			t.Errorf("ldap-only login page lacks %q", want)
		}
	}
	if strings.Contains(body, `name="email"`) || strings.Contains(body, "Войти через LDAP") {
		t.Error("ldap-only login page must draw just the directory form")
	}
}

func TestPasswordLogin(t *testing.T) {
	const secret = "correct horse battery staple"
	h := newHarnessWith(t, func(c *config.Config) {
		c.Auth.LoginProviders = []string{"password"}
		c.Auth.Password = config.PasswordConfig{MaxFailures: 2, LockFor: 600 * time.Millisecond}
	})
	ctx := context.Background()
	u, _, err := h.app.EnsureAccount(ctx, "bob@example.com", "Bob")
	if err != nil {
		h.t.Fatal(err)
	}
	hash, err := password.Hash(secret)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.app.Accounts.SetPassword(ctx, u.ID, hash); err != nil {
		h.t.Fatal(err)
	}
	if status, _, body := h.do("GET", "/login", "", nil, nil); status != http.StatusOK ||
		!strings.Contains(body, "action=\"/login/password\"") || !strings.Contains(body, "name=\"email\"") || !strings.Contains(body, "name=\"password\"") {
		h.t.Fatalf("the login page does not draw the password form: %d", status)
	}
	b := h.browser()
	// The provider's own address only leads back to the page.
	if status, head, _ := h.send(b, "GET", "/login/password?next=/d/x/", nil); status != http.StatusSeeOther || head.Get("Location") != "/login?form=password&next=%2Fd%2Fx%2F" {
		h.t.Fatalf("GET /login/password: %d %s", status, head.Get("Location"))
	}
	status, _, form := h.send(b, "GET", "/login", nil)
	csrf := hiddenValue(form, "_csrf")
	if status != http.StatusOK || csrf == "" || !strings.Contains(form, "class=\"card login\"") {
		h.t.Fatalf("the form or its token is missing: %d", status)
	}
	// A foreign site must not be able to post this form for the user.
	status, _, body := h.send(b, "POST", "/login/password", url.Values{"email": {"bob@example.com"}, "password": {secret}})
	if status != http.StatusForbidden || !strings.Contains(body, "Форма устарела") || !strings.Contains(body, "name=\"password\"") {
		h.t.Fatalf("without the token: %d, want 403 on the page with the form", status)
	}
	login := func(email, pw string) (int, string) {
		v := url.Values{"email": {email}, "password": {pw}, "_csrf": {csrf}}
		status, head, body := h.send(b, "POST", "/login/password", v)
		if strings.Contains(body, "horse") {
			h.t.Fatal("the password came back in the answer")
		}
		return status, head.Get("Location")
	}
	if status, _ := login("bob@example.com", "wrong password"); status != http.StatusUnauthorized {
		h.t.Fatalf("a wrong password: %d, want 401", status)
	}
	// A refusal comes back to the form and says nothing it should not.
	v := url.Values{"email": {"bob@example.com"}, "password": {"wrong password"}, "_csrf": {csrf}}
	if status, _, body := h.send(b, "POST", "/login/password", v); status != http.StatusUnauthorized ||
		!strings.Contains(body, "Неверный email или пароль") || !strings.Contains(body, "name=\"password\"") {
		h.t.Fatalf("a refusal must return to the form: %d", status)
	}
	if status, _ := login("nobody@example.com", secret); status != http.StatusUnauthorized {
		h.t.Fatalf("an unknown account: %d, want 401", status)
	}
	// Two failures in a row lock the account, even against the right password.
	if status, _ := login("bob@example.com", "wrong password again"); status != http.StatusUnauthorized {
		h.t.Fatalf("a wrong password: %d, want 401", status)
	}
	if status, _ := login("bob@example.com", secret); status != http.StatusUnauthorized {
		h.t.Fatalf("a locked account was let in: %d", status)
	}
	time.Sleep(700 * time.Millisecond)
	status, loc := login("bob@example.com", secret)
	if status != http.StatusSeeOther || loc != "/dashboard" {
		h.t.Fatalf("after the lock expired: %d %s", status, loc)
	}
	status, _, body = h.send(b, "GET", "/dashboard", nil)
	if status != http.StatusOK || !strings.Contains(body, "bob@example.com") {
		h.t.Fatalf("the dashboard after login: %d", status)
	}
}

// The administrator account is created at startup and follows its configured
// password; running it again, as every replica does, changes nothing.
func TestEnsureAdmin(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) {
		c.Auth.LoginProviders = []string{"password"}
		c.Auth.AdminEmails = []string{"admin@example.com"}
		c.Auth.BootstrapAdminEmail, c.Auth.BootstrapAdminPassword = "admin@example.com", "first-password-1"
	})
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := h.app.EnsureAdmin(ctx); err != nil {
			h.t.Fatal(err)
		}
	}
	u, err := h.app.Accounts.FindUser(ctx, "Admin@Example.com")
	if err != nil || !u.HasRole(domain.RoleAdmin) {
		h.t.Fatalf("the administrator account: %v %v", u, err)
	}
	if list, err := h.app.Svc.ListArtifacts(ctx, &auth.Principal{UserID: u.ID, Kind: auth.KindHuman}, 10, 0); err != nil || len(list) != 1 {
		h.t.Fatalf("the administrator's welcome document: %d %v", len(list), err)
	}
	b := h.browser()
	_, _, form := h.send(b, "GET", "/login", nil)
	csrf := hiddenValue(form, "_csrf")
	login := func(pw string) int {
		status, _, _ := h.send(b, "POST", "/login/password", url.Values{"email": {"admin@example.com"}, "password": {pw}, "_csrf": {csrf}})
		return status
	}
	if login("first-password-1") != http.StatusSeeOther {
		h.t.Fatalf("the configured password does not log in: %d", login("first-password-1"))
	}
	h.app.Cfg.Auth.BootstrapAdminPassword = "second-password-2"
	if err := h.app.EnsureAdmin(ctx); err != nil {
		h.t.Fatal(err)
	}
	if login("first-password-1") != http.StatusUnauthorized {
		h.t.Fatal("the old password still logs in")
	}
	if login("second-password-2") != http.StatusSeeOther {
		h.t.Fatal("the new password does not log in")
	}
}

// A page rendered between loading a form and submitting it must not replace
// the CSRF token: the form carries the old one. EnsureCSRF once minted a new
// token on every page, which broke any form opened before another tab.
func TestCSRFTokenSurvivesOtherPages(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) { c.Auth.LoginProviders = []string{"password"} })
	b := h.browser()
	_, _, first := h.send(b, "GET", "/login", nil)
	token := hiddenValue(first, "_csrf")
	_, _, second := h.send(b, "GET", "/login", nil)
	if got := hiddenValue(second, "_csrf"); got != token {
		h.t.Fatalf("a second page replaced the token: %q, then %q", token, got)
	}
	v := url.Values{"email": {"x@example.com"}, "password": {"wrong password"}, "_csrf": {token}}
	if status, _, _ := h.send(b, "POST", "/login/password", v); status != http.StatusUnauthorized {
		h.t.Fatalf("the form's token no longer passes: %d, want 401 (a refused login, not a refused token)", status)
	}
}

// Every published page gets the colour scheme switch at serve time, whatever
// rendered it, and the sandbox that confines the page stays as it was.
func TestReaderCarriesTheThemeSwitch(t *testing.T) {
	h := newHarness(t)
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("theme", "# A page\n\nText with [a link](https://example.com).\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build: %s (%s)", got.Status, got.Error)
	}
	status, head, body := h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, nil)
	if status != http.StatusOK {
		h.t.Fatalf("reader: %d", status)
	}
	for _, want := range []string{"<style id=\"aifolio-theme\">", "id=\"aifolio-theme-toggle\"", "prefers-color-scheme", "data-bs-theme"} {
		if !strings.Contains(body, want) {
			h.t.Fatalf("the page lacks %s", want)
		}
	}
	if csp := head.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") {
		h.t.Fatalf("the page is not confined the way it was: %s", csp)
	}
}

// The public link of an artifact points at the reader host when one is
// configured, and the page is really served there; without a reader host the
// link is the service's own origin.
func TestPublicLinkFollowsTheReaderHost(t *testing.T) {
	h := newHarness(t) // the harness configures read.aifolio.test
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("link", "# Link\n\nText.\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	want := "http://read.aifolio.test/d/" + out.Artifact.ArtifactID + "/"
	if out.Artifact.URL != want {
		h.t.Fatalf("url: %s, want %s", out.Artifact.URL, want)
	}
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build: %s (%s)", got.Status, got.Error)
	}
	// The same document under the main host is not what the link promises:
	// the link must work as it is, on the reader host.
	u, _ := url.Parse(want)
	req, _ := http.NewRequest("GET", h.server.URL+u.Path, nil)
	req.Host = u.Host
	resp, err := h.server.Client().Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("the reader host does not serve the link: %d", resp.StatusCode)
	}
	dash, _ := http.NewRequest("GET", h.server.URL+"/dashboard", nil)
	dash.Host = u.Host
	resp, err = h.server.Client().Do(dash)
	dashStatus := 0
	if resp != nil {
		dashStatus = resp.StatusCode
	}
	if err != nil || dashStatus != http.StatusNotFound {
		if resp != nil {
			resp.Body.Close()
		}
		h.t.Fatalf("the reader host must serve nothing but documents: status %d, err %v", dashStatus, err)
	}

	plain := newHarnessWith(t, func(c *config.Config) { c.PublicHosts = nil })
	res, rpcErr = plain.tool("publish_artifact", plain.publishArgs("link", "# Link\n\nText.\n"))
	if rpcErr != nil {
		plain.t.Fatal(rpcErr)
	}
	if got := plain.decode(res).Artifact.URL; got != "http://aifolio.test/d/"+plain.decode(res).Artifact.ArtifactID+"/" {
		plain.t.Fatalf("without a reader host the link must be the main origin: %s", got)
	}
}

// Closing a link must be reversible from the dashboard, as the page promises:
// the artifact stays in the list as closed, its page offers «Восстановить»,
// and restoring brings the same link back. Agents do not see closed links.
func TestClosedLinkCanBeRestoredFromTheDashboard(t *testing.T) {
	h := newHarness(t)
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("closed", "# Closed\n\nText.\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build: %s (%s)", got.Status, got.Error)
	}
	id := out.Artifact.ArtifactID
	b := h.browser()
	// A dashboard session for the owner.
	rec := httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), h.user.ID)
	b.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	status, _, page := h.send(b, "GET", "/dashboard", nil)
	csrf := hiddenValue(page, "_csrf")
	if status != http.StatusOK || csrf == "" {
		h.t.Fatalf("dashboard: %d", status)
	}
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/delete", url.Values{"_csrf": {csrf}, "version": {"1"}}); status != http.StatusSeeOther {
		h.t.Fatalf("delete: %d", status)
	}
	if status, _, _ := h.do("GET", "/d/"+id+"/", "", nil, nil); status != http.StatusNotFound {
		h.t.Fatalf("the link must close at once: %d", status)
	}
	if res, _ := h.tool("list_artifacts", nil); strings.Contains(h.text(res)+string(res.StructuredContent), id) {
		h.t.Fatal("a closed link is visible to agents")
	}
	// The dashboard hides closed links by default; the closed list keeps them
	// and tells the truth about them.
	if status, _, page = h.send(b, "GET", "/dashboard", nil); status != http.StatusOK || strings.Contains(page, ">закрыта</a>") {
		h.t.Fatalf("a closed link stayed in the default list: %d", status)
	}
	if status, _, page = h.send(b, "GET", "/dashboard?state=closed", nil); status != http.StatusOK || !strings.Contains(page, ">закрыта</a>") {
		h.t.Fatalf("the closed link vanished from the closed list: %d", status)
	}
	if status, _, page = h.send(b, "GET", "/dashboard?state=all", nil); status != http.StatusOK || !strings.Contains(page, ">закрыта</a>") {
		h.t.Fatalf("the closed link vanished from the all list: %d", status)
	}
	if status, _, page = h.send(b, "GET", "/dashboard/artifacts/"+id, nil); status != http.StatusOK || !strings.Contains(page, "Восстановить") || !strings.Contains(page, "ссылка закрыта") {
		h.t.Fatalf("the page of a closed link offers no way back: %d", status)
	}
	version := hiddenValue(page, "version")
	// Deleting twice is refused rather than silently accepted.
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/delete", url.Values{"_csrf": {csrf}, "version": {version}}); status == http.StatusSeeOther {
		h.t.Fatal("a closed link was closed again")
	}
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/restore", url.Values{"_csrf": {csrf}, "version": {version}}); status != http.StatusSeeOther {
		h.t.Fatalf("restore: %d", status)
	}
	if status, _, body := h.do("GET", "/d/"+id+"/", "", nil, nil); status != http.StatusOK || !strings.Contains(body, "Closed") {
		h.t.Fatalf("the same link must serve the page again: %d", status)
	}
	if res, _ := h.tool("get_artifact", map[string]any{"artifact_id": id}); res.IsError {
		h.t.Fatalf("the restored artifact is invisible to agents: %s", h.text(res))
	}
	if status, _, page = h.send(b, "GET", "/dashboard/artifacts/"+id, nil); status != http.StatusOK || strings.Contains(page, "Восстановить") {
		h.t.Fatal("a restored artifact still offers a restore")
	}
}

// Every state change leaves an audit entry in the transaction that made it; a
// refused change leaves none; nothing secret is written; the dashboard shows
// the account's entries with an action filter (#9).
func TestAuditLogRecordsActions(t *testing.T) {
	const secret = "audit horse battery staple"
	h := newHarnessWith(t, func(c *config.Config) {
		c.Auth.LoginProviders = []string{"password"}
		c.Retention.Audit = 90 * 24 * time.Hour
	})
	ctx := context.Background()
	auditCount := func(action domain.AuditAction) int {
		h.t.Helper()
		_, n, err := h.app.Accounts.Audit(ctx, h.user.ID, action, 200, 0)
		if err != nil {
			h.t.Fatal(err)
		}
		return n
	}
	// The harness itself issued one token through the CLI: it is logged too.
	base := auditCount("")
	if n := auditCount(domain.AuditClose); n != 0 {
		h.t.Fatalf("a fresh account has %d closed links", n)
	}
	publish := func(key, content string) published {
		res, rpcErr := h.tool("publish_artifact", h.publishArgs(key, content))
		if rpcErr != nil {
			h.t.Fatal(rpcErr)
		}
		return h.decode(res)
	}
	// Two revisions, so there is something to roll back to.
	first := publish("audit-1", "# One\n\nText.\n")
	h.settle(first.Build.BuildID)
	second := publish("audit-2", "# Two\n\nText.\n")
	if got := h.settle(second.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("second build: %s", got.Status)
	}
	id := first.Artifact.ArtifactID
	if n := auditCount(""); n != base {
		h.t.Fatalf("publishing is not an audited change: %d", n)
	}
	b := h.browser()
	rec := httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), h.user.ID)
	b.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	status, _, page := h.send(b, "GET", "/dashboard/artifacts/"+id, nil)
	csrf := hiddenValue(page, "_csrf")
	version := hiddenValue(page, "version")
	if status != http.StatusOK || csrf == "" {
		h.t.Fatalf("detail page: %d", status)
	}
	// A refused change (stale version) is not an action: nothing is logged.
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/delete", url.Values{"_csrf": {csrf}, "version": {"99"}}); status == http.StatusSeeOther {
		h.t.Fatal("a stale version deleted the artifact")
	}
	if n := auditCount(domain.AuditClose); n != 0 {
		h.t.Fatalf("a refused deletion was logged: %d", n)
	}
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/delete", url.Values{"_csrf": {csrf}, "version": {version}}); status != http.StatusSeeOther {
		h.t.Fatalf("delete: %d", status)
	}
	if status, _, page = h.send(b, "GET", "/dashboard/artifacts/"+id, nil); status != http.StatusOK {
		h.t.Fatalf("closed detail: %d", status)
	}
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/restore", url.Values{"_csrf": {hiddenValue(page, "_csrf")}, "version": {hiddenValue(page, "version")}}); status != http.StatusSeeOther {
		h.t.Fatalf("restore: %d", status)
	}
	// The rollback names the revision it switched to.
	status, _, page = h.send(b, "GET", "/dashboard/artifacts/"+id, nil)
	if status, _, _ = h.send(b, "POST", "/dashboard/artifacts/"+id+"/rollback", url.Values{"_csrf": {hiddenValue(page, "_csrf")}, "version": {hiddenValue(page, "version")}, "build_id": {first.Build.BuildID}}); status != http.StatusSeeOther {
		h.t.Fatalf("rollback: %d", status)
	}
	// Tokens: the dashboard issues and revokes; the entry keeps the label, never the value.
	status, _, page = h.send(b, "GET", "/dashboard/connections", nil)
	csrf = hiddenValue(page, "_csrf")
	status, _, created := h.send(b, "POST", "/dashboard/connections", url.Values{"_csrf": {csrf}, "label": {"codex-audit"}, "ttl": {"720h"}})
	if status != http.StatusOK {
		h.t.Fatalf("token create: %d", status)
	}
	token := regexp.MustCompile("afp_[A-Za-z0-9]+").FindString(created)
	if token == "" {
		h.t.Fatal("the created page shows no token")
	}
	var connID string
	if conns, err := h.app.Accounts.ListConnections(ctx, h.user.ID); err != nil {
		h.t.Fatal(err)
	} else {
		for _, c := range conns {
			if c.Label == "codex-audit" {
				connID = c.ID
			}
		}
	}
	if connID == "" {
		h.t.Fatal("the dashboard token is not listed")
	}
	if status, _, _ = h.send(b, "POST", "/dashboard/connections/"+connID+"/revoke", url.Values{"_csrf": {csrf}}); status != http.StatusSeeOther {
		h.t.Fatalf("revoke: %d", status)
	}
	// A repeated revocation changes nothing and is not logged again.
	if err := h.app.Accounts.RevokeConnection(ctx, h.user.ID, connID, "cli"); err != nil {
		h.t.Fatal(err)
	}
	// A login is logged by the provider that established it, with no credential.
	hash, err := password.Hash(secret)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.app.Accounts.SetPassword(ctx, h.user.ID, hash); err != nil {
		h.t.Fatal(err)
	}
	lb := h.browser()
	_, _, form := h.send(lb, "GET", "/login", nil)
	if status, _, _ = h.send(lb, "POST", "/login/password", url.Values{"email": {"alice@example.com"}, "password": {secret}, "_csrf": {hiddenValue(form, "_csrf")}}); status != http.StatusSeeOther {
		h.t.Fatalf("login: %d", status)
	}
	entries, total, err := h.app.Accounts.Audit(ctx, h.user.ID, "", 200, 0)
	if err != nil || total != base+6 {
		h.t.Fatalf("entries: %v %d", err, total)
	}
	all := "Найдено: " + fmt.Sprintf("%d", base+6)
	want := []struct {
		action domain.AuditAction
		via    string
		target string
		detail string
	}{
		{domain.AuditLogin, "password", "", ""},
		{domain.AuditTokenRevoke, "session", connID, "codex-audit"},
		{domain.AuditTokenCreate, "session", connID, "codex-audit"},
		{domain.AuditRollback, "session", id, first.Build.BuildID},
		{domain.AuditRestore, "session", id, ""},
		{domain.AuditClose, "session", id, ""},
	}
	for i, w := range want {
		e := entries[i]
		if e.AccountID != h.user.ID || e.Action != w.action || e.Via != w.via || e.TargetID != w.target || e.Detail != w.detail || e.At.IsZero() {
			h.t.Fatalf("entry %d: %+v, want %+v", i, e, w)
		}
	}
	for _, e := range entries {
		if strings.Contains(e.Detail, token) || strings.Contains(e.Detail, secret) {
			t.Fatal("a secret reached the audit log")
		}
	}
	// The page lists the account's entries, filters by action, ignores unknown filters.
	status, _, page = h.send(b, "GET", "/dashboard/audit", nil)
	if status != http.StatusOK || !strings.Contains(page, all) {
		h.t.Fatalf("audit page: %d", status)
	}
	for _, s := range []string{"Удаление", "Восстановление", "Откат ревизии", "Выпуск токена", "Отзыв токена", "Вход", "дашборд", "пароль", "codex-audit", first.Build.BuildID, "/dashboard/artifacts/" + id + "", "Записи хранятся 90 дней"} {
		if !strings.Contains(page, s) {
			h.t.Fatalf("the audit page lacks %q", s)
		}
	}
	if strings.Contains(page, token) || strings.Contains(page, secret) {
		h.t.Fatal("the audit page shows a secret")
	}
	if status, _, page = h.send(b, "GET", "/dashboard/audit?action=close", nil); status != http.StatusOK || !strings.Contains(page, "Найдено: 1") || strings.Contains(page, "codex-audit") || !strings.Contains(page, "Удаление") {
		h.t.Fatalf("filter by action: %d", status)
	}
	if status, _, page = h.send(b, "GET", "/dashboard/audit?action=nonsense", nil); status != http.StatusOK || !strings.Contains(page, all) {
		h.t.Fatalf("an unknown filter must mean all: %d", status)
	}
	// Another account sees only its own entries.
	other, err := h.app.Accounts.CreateUser(ctx, "bob@example.com", "Bob")
	if err != nil {
		h.t.Fatal(err)
	}
	ob := h.browser()
	rec = httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), other.ID)
	ob.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	if status, _, page = h.send(ob, "GET", "/dashboard/audit", nil); status != http.StatusOK || !strings.Contains(page, "Записей пока нет") || strings.Contains(page, "codex-audit") {
		h.t.Fatalf("another account's audit page: %d", status)
	}
}

// The artifact list hides closed links by default and filters/sorts the rest:
// state, format, publication, title search, sort by title or update time (#49).
func TestArtifactListFiltersAndSort(t *testing.T) {
	h := newHarness(t)
	publish := func(key, format, title, content string) string {
		h.t.Helper()
		res, rpcErr := h.tool("publish_artifact", map[string]any{"content": content, "format": format, "title": title, "idempotency_key": key, "wait_seconds": 0})
		if rpcErr != nil {
			h.t.Fatal(rpcErr)
		}
		out := h.decode(res)
		if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
			h.t.Fatalf("%s: build %s (%s)", key, got.Status, got.Error)
		}
		time.Sleep(1050 * time.Millisecond) // stamps have second precision: keep them distinct
		return out.Artifact.ArtifactID
	}
	beta := publish("l1", "markdown", "Бета", "# Бета\n\nТекст.\n")
	publish("l2", "markdown", "альфа", "# альфа\n\nТекст.\n")
	publish("l3", "html", "Яблоко", "<!DOCTYPE html><html><head><title>Яблоко</title></head><body><p>x</p></body></html>")
	// Never published: a row without a build.
	now := time.Now().UTC()
	draft := domain.NewID()
	if err := h.app.Store.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		return q.InsertArtifact(ctx, &domain.Artifact{ID: draft, OwnerID: h.user.ID, ConnectionID: "test", Title: "Черновик",
			Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		h.t.Fatal(err)
	}
	b := h.browser()
	rec := httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), h.user.ID)
	b.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	list := func(query string) string {
		h.t.Helper()
		status, _, page := h.send(b, "GET", "/dashboard"+query, nil)
		if status != http.StatusOK {
			h.t.Fatalf("GET /dashboard%s: %d", query, status)
		}
		return page
	}
	order := func(page string, titles ...string) {
		h.t.Helper()
		last := -1
		for _, title := range titles {
			i := strings.Index(page, ">"+title+"</a>")
			if i < 0 {
				h.t.Fatalf("list lacks %q", title)
			}
			if i < last {
				h.t.Fatalf("list order is wrong around %q", title)
			}
			last = i
		}
	}
	// Default: only active artifacts, newest update first; filters are on the page.
	page := list("")
	for _, want := range []string{`name="q"`, `name="state"`, `name="format"`, `name="published"`, `name="sort"`, `name="dir"`, "Показать"} {
		if !strings.Contains(page, want) {
			h.t.Fatalf("filters lack %q", want)
		}
	}
	order(page, "Черновик", "Яблоко", "альфа", "Бета")
	// By title: case-insensitive, А→Я, and the direction flips it.
	order(list("?sort=title"), "альфа", "Бета", "Черновик", "Яблоко")
	order(list("?sort=title&dir=desc"), "Яблоко", "Черновик", "Бета", "альфа")
	// By time, oldest first.
	order(list("?sort=updated&dir=asc"), "Бета", "альфа", "Яблоко", "Черновик")
	// Format, publication and title filters.
	if page = list("?format=html"); !strings.Contains(page, ">Яблоко</a>") || strings.Contains(page, ">Бета</a>") {
		h.t.Fatal("the format filter let another format through")
	}
	if page = list("?published=no"); !strings.Contains(page, ">Черновик</a>") || strings.Contains(page, ">альфа</a>") {
		h.t.Fatal("the publication filter is wrong for an unpublished artifact")
	}
	if page = list("?published=yes"); strings.Contains(page, ">Черновик</a>") || !strings.Contains(page, ">альфа</a>") {
		h.t.Fatal("the publication filter let an unpublished artifact through")
	}
	if page = list("?q=" + url.QueryEscape("АЛЬФ")); !strings.Contains(page, ">альфа</a>") || strings.Contains(page, ">Бета</a>") {
		h.t.Fatal("the title search is not a case-insensitive substring")
	}
	// Filters combine with each other and with the sort.
	order(list("?format=markdown&sort=title"), "альфа", "Бета", "Черновик")
	order(list("?q="+url.QueryEscape("е")+"&format=markdown&sort=title"), "Бета", "Черновик")
	// Nothing matched: its own empty state with a reset link.
	page = list("?q=" + url.QueryEscape("нет-такого"))
	if !strings.Contains(page, "Ничего не найдено") || !strings.Contains(page, `href="/dashboard"`) {
		h.t.Fatal("the filtered empty list looks like an empty account")
	}
	// Closing a link removes it from the default list; state brings it back.
	csrf := hiddenValue(list("?state=all"), "_csrf")
	if status, _, _ := h.send(b, "POST", "/dashboard/artifacts/"+beta+"/delete", url.Values{"_csrf": {csrf}, "version": {"1"}}); status != http.StatusSeeOther {
		h.t.Fatalf("delete: %d", status)
	}
	if page = list(""); strings.Contains(page, ">Бета</a>") || !strings.Contains(page, ">альфа</a>") {
		h.t.Fatal("a closed link stayed in the default list")
	}
	if page = list("?state=closed"); !strings.Contains(page, ">Бета</a>") || strings.Contains(page, ">альфа</a>") {
		h.t.Fatal("the closed state does not show exactly the closed links")
	}
	if page = list("?state=all"); !strings.Contains(page, ">Бета</a>") || !strings.Contains(page, ">альфа</a>") {
		h.t.Fatal("the all state hides something")
	}
	// A truly empty account keeps the onboarding hint; an empty closed state
	// says so instead.
	empty := newHarness(t)
	rec = httptest.NewRecorder()
	empty.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), empty.user.ID)
	eb := empty.browser()
	eb.Jar.SetCookies(u(empty.server.URL), rec.Result().Cookies())
	if status, _, body := empty.send(eb, "GET", "/dashboard", nil); status != http.StatusOK || !strings.Contains(body, "Пока пусто") {
		h.t.Fatalf("empty account: %d", status)
	}
	if status, _, body := empty.send(eb, "GET", "/dashboard?state=closed", nil); status != http.StatusOK || !strings.Contains(body, "Закрытых артефактов нет") {
		h.t.Fatalf("empty closed list: %d", status)
	}
}

func u(raw string) *url.URL {
	parsed, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return parsed
}

// The tab and the link preview carry the artifact's title wherever the document
// left none — Quarto names an untitled page "index". A rendered document that
// has no top-level heading at all also gets the title as its visible heading;
// a page with a heading of its own is left alone, and an html artifact keeps
// the title its author wrote. A blind agent noticed the "index" tab (#34).
func TestPageCarriesTheArtifactTitle(t *testing.T) {
	h := newHarness(t)
	publish := func(key, format, title, content string) string {
		h.t.Helper()
		res, rpcErr := h.tool("publish_artifact", map[string]any{"content": content, "format": format, "title": title, "idempotency_key": key, "wait_seconds": 0})
		if rpcErr != nil {
			h.t.Fatal(rpcErr)
		}
		out := h.decode(res)
		if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
			h.t.Fatalf("%s: build %s (%s)", key, got.Status, got.Error)
		}
		status, _, body := h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, nil)
		if status != http.StatusOK {
			h.t.Fatalf("%s: page status %d", key, status)
		}
		return body
	}
	page := publish("t1", "markdown", "Отчёт без заголовка", "## Только подзаголовок\n\nТекст.\n")
	for _, want := range []string{
		"<title>Отчёт без заголовка</title><meta property=\"og:title\" content=\"Отчёт без заголовка\">",
		"<main class=\"content\"><h1 id=\"aifolio-title\">Отчёт без заголовка</h1>",
	} {
		if !strings.Contains(page, want) {
			h.t.Fatalf("the page lacks %q:\n%s", want, page)
		}
	}
	// The stand-in renderer prints the document as it is, so a heading reaches
	// the page as raw HTML, which Markdown allows.
	if page = publish("t2", "markdown", "Второй", "<h1>Своё</h1>\n\nТекст.\n"); !strings.Contains(page, "<title>Второй</title>") || strings.Contains(page, "<h1 id=\"aifolio-title\">") {
		h.t.Fatalf("a page with its own heading got a second one:\n%s", page)
	}
	page = publish("t3", "html", "Не моё", "<!DOCTYPE html><html><head><title>Авторское</title></head><body><p>x</p></body></html>")
	if !strings.Contains(page, "<title>Авторское</title>") || strings.Contains(page, "og:title") {
		h.t.Fatalf("the author's html title was replaced:\n%s", page)
	}
}

// The brand icon is embedded in the binary: it is served on the dashboard host
// and on the public reader host, the layout links it, and published documents
// carry it inline (their sandbox allows img-src data: only). An html artifact
// with its own icon keeps it.
func TestFaviconAndBrand(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct{ path, ctype, marker string }{
		{"/favicon.svg", "image/svg+xml", "<svg"},
		{"/favicon.ico", "image/x-icon", "\x00\x00\x01\x00"},
		{"/apple-touch-icon.png", "image/png", "\x89PNG"},
	} {
		status, head, body := h.do("GET", c.path, "", nil, nil)
		if status != http.StatusOK {
			t.Fatalf("%s: %d", c.path, status)
		}
		if ct := head.Get("Content-Type"); ct != c.ctype {
			t.Errorf("%s content type %q, want %q", c.path, ct, c.ctype)
		}
		if !strings.Contains(body, c.marker) {
			t.Errorf("%s body is not the expected image", c.path)
		}
		if cc := head.Get("Cache-Control"); cc == "" {
			t.Errorf("%s is served without a cache header", c.path)
		}
	}
	// The login page uses the shared layout: icons and brand mark are there.
	_, _, login := h.do("GET", "/login", "", nil, nil)
	for _, want := range []string{
		`href="/favicon.svg"`, `href="/favicon.ico"`, `href="/apple-touch-icon.png"`,
		`class="brand-mark" src="/favicon.svg"`, `name="theme-color"`,
	} {
		if !strings.Contains(login, want) {
			t.Fatalf("the login page lacks %s", want)
		}
	}
	// The reader host serves the icons too, and nothing else of the dashboard.
	readHost := func(p string) int {
		req, err := http.NewRequest("GET", h.server.URL+p, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "read.aifolio.test"
		resp, err := h.server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, p := range []string{"/favicon.svg", "/favicon.ico", "/apple-touch-icon.png"} {
		if got := readHost(p); got != http.StatusOK {
			t.Errorf("reader host %s: %d, want 200", p, got)
		}
	}
	for _, p := range []string{"/login", "/dashboard", "/"} {
		if got := readHost(p); got != http.StatusNotFound {
			t.Errorf("reader host %s: %d, want 404", p, got)
		}
	}
	// A published page carries the icon inline, before its title.
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("favicon", "# Иконка\n\nТекст.\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build: %s (%s)", got.Status, got.Error)
	}
	_, _, doc := h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, nil)
	icon := `<link rel="icon" type="image/png" href="data:image/png;base64,`
	if n := strings.Count(doc, icon); n != 1 {
		t.Fatalf("the published page carries the inline favicon %d times, want 1", n)
	}
	// An author's icon in an html artifact is not replaced.
	res, rpcErr = h.tool("publish_artifact", map[string]any{
		"format": "html", "idempotency_key": "favicon-own", "title": "Своя иконка", "wait_seconds": 0,
		"content": `<!DOCTYPE html><html><head><link rel="icon" type="image/gif" href="data:image/gif;base64,R0lGODlhAQABAAAAACw="><title>Своя</title></head><body><p>Текст</p></body></html>`,
	})
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out = h.decode(res)
	_, _, own := h.do("GET", "/d/"+out.Artifact.ArtifactID+"/", "", nil, nil)
	if !strings.Contains(own, "image/gif") || strings.Contains(own, icon) {
		t.Fatal("the author's own favicon was replaced by the service icon")
	}
}

// The worker's maintenance pass forgets what retention allows and nothing
// else: a failed build older than its window loses its body and error text
// but keeps its row, a link closed past the restore window disappears with
// its revision and its quota comes back, while everything younger and the
// published revision stay whole. The dashboard says the window it enforces.
func TestMaintenancePassForgetsWhatRetentionAllows(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	day := 24 * time.Hour
	now := time.Now().UTC()
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("keep", "# Хранить\n\nТекст.\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build: %s (%s)", got.Status, got.Error)
	}
	kept := out.Artifact.ArtifactID
	failed, closed, closedBuild := domain.NewID(), domain.NewID(), domain.NewID()
	old := now.Add(-8 * day)
	closedAt := now.Add(-31 * day)
	if err := h.app.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if err := q.InsertBuild(ctx, &domain.Build{ID: failed, ArtifactID: kept, Status: domain.BuildFailed, Error: "old failure",
			FinishedAt: &old, CreatedAt: old, SourceInline: []byte("source"), SourceSize: 6, SHA256: "s", Idempotency: "test:old", RequestHash: "r"}); err != nil {
			return err
		}
		if _, err := q.AddUserBytes(ctx, h.user.ID, 6, 0); err != nil {
			return err
		}
		if err := q.InsertArtifact(ctx, &domain.Artifact{ID: closed, OwnerID: h.user.ID, ConnectionID: "test", Title: "Старое", Format: domain.FormatMarkdown,
			Visibility: domain.VisibilityLink, Version: 2, PublishedBuildID: &closedBuild, CreatedAt: closedAt, UpdatedAt: closedAt, DeletedAt: &closedAt}); err != nil {
			return err
		}
		if err := q.InsertBuild(ctx, &domain.Build{ID: closedBuild, ArtifactID: closed, Status: domain.BuildSucceeded, FinishedAt: &closedAt, CreatedAt: closedAt,
			SourceInline: []byte("notes"), SourceSize: 5, SHA256: "s", Idempotency: "test:closed", RequestHash: "r"}); err != nil {
			return err
		}
		_, err := q.AddUserBytes(ctx, h.user.ID, 5, 0)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	bytesUsed := func() int64 {
		h.t.Helper()
		var u *domain.User
		if err := h.app.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
			var err error
			u, err = q.GetUser(ctx, h.user.ID)
			return err
		}); err != nil {
			h.t.Fatal(err)
		}
		return u.BytesUsed
	}
	before := bytesUsed()
	b := h.browser()
	rec := httptest.NewRecorder()
	h.app.Sessions.Start(rec, httptest.NewRequest("GET", "/", nil), h.user.ID)
	b.Jar.SetCookies(u(h.server.URL), rec.Result().Cookies())
	// The dashboard states the window the service enforces.
	_, _, page := h.send(b, "GET", "/dashboard/artifacts/"+closed, nil)
	if !strings.Contains(page, "в течение 30 дней") {
		h.t.Fatal("the closed artifact page does not state the restore window")
	}
	if _, _, live := h.send(b, "GET", "/dashboard/artifacts/"+kept, nil); !strings.Contains(live, "Через 30 дней") {
		h.t.Fatal("the delete confirmation does not state when the document is deleted for good")
	}
	// Past the window a restore is refused, and nothing has been deleted yet.
	csrf := hiddenValue(page, "_csrf")
	if status, _, _ := h.send(b, "POST", "/dashboard/artifacts/"+closed+"/restore", url.Values{"_csrf": {csrf}, "version": {"2"}}); status == http.StatusSeeOther {
		h.t.Fatal("a link closed 31 days ago was restored")
	}
	if status, _, _ := h.send(b, "GET", "/dashboard/artifacts/"+closed, nil); status != http.StatusOK {
		h.t.Fatalf("the closed artifact is gone before the pass: %d", status)
	}
	// The pass.
	rep, err := h.worker.Maintain(ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	if !rep.Claimed || rep.BuildsCleared != 1 || rep.ArtifactsDeleted != 1 || rep.BytesReturned != 11 || len(rep.Problems) != 0 {
		h.t.Fatalf("pass: %+v", rep)
	}
	if after := bytesUsed(); after != before-11 {
		h.t.Fatalf("quota: before %d, after %d; want %d", before, after, before-11)
	}
	if err := h.app.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		row, err := q.GetBuild(ctx, failed)
		if err != nil {
			return err
		}
		if row.Status != domain.BuildFailed || row.Error != "" || row.SourceSize != 0 || row.SourceInline != nil {
			h.t.Fatalf("the failed build must keep its row and lose its content: %+v", row)
		}
		if _, err := q.GetArtifact(ctx, closed); !domain.IsKind(err, domain.KindNotFound) {
			h.t.Fatalf("the closed artifact is still there: %v", err)
		}
		return nil
	}); err != nil {
		h.t.Fatal(err)
	}
	if status, _, _ := h.send(b, "GET", "/dashboard/artifacts/"+closed, nil); status != http.StatusNotFound {
		h.t.Fatalf("the closed artifact page: %d, want 404", status)
	}
	// The kept artifact and its page are whole.
	if status, _, body := h.do("GET", "/d/"+kept+"/", "", nil, nil); status != http.StatusOK || !strings.Contains(body, "Хранить") {
		h.t.Fatalf("the published page: %d", status)
	}
	// A second call inside the period does nothing.
	if rep, err = h.worker.Maintain(ctx); err != nil || rep.Claimed {
		h.t.Fatalf("a second pass ran inside the period: %+v %v", rep, err)
	}
}

// /metrics shows the service in numbers: the queue as the database counts it,
// renders by outcome, published page sizes, and responses by surface and
// status — a request without a token is a denial, a failing render a failure.
func TestMetricsEndpoint(t *testing.T) {
	h := newHarness(t)
	metrics := func(wants ...string) {
		h.t.Helper()
		status, _, body := h.do("GET", "/metrics", "", nil, nil)
		if status != http.StatusOK {
			h.t.Fatalf("metrics: %d", status)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				h.t.Fatalf("metrics lack %q", want)
			}
		}
	}
	// No token: a denial on the MCP surface, counted by code.
	if status, _, _ := h.do("POST", "/mcp", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil); status != http.StatusUnauthorized {
		h.t.Fatalf("mcp without a token: %d", status)
	}
	metrics(`aifolio_http_responses_total{code="401",surface="mcp"} 1`)
	// A publication queues a build: the gauges follow the database before the
	// worker gets to it.
	res, rpcErr := h.tool("publish_artifact", h.publishArgs("metrics", "# Метрики\n\nТекст.\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out := h.decode(res)
	metrics("aifolio_builds_queued 1", "aifolio_builds_running 0")
	if age := regexp.MustCompile(`aifolio_queue_oldest_queued_age_seconds ([0-9.]+)`).FindStringSubmatch(h.metricsBody()); age == nil || age[1] == "0" {
		h.t.Fatalf("the oldest queued build has no age while one is queued")
	}
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildSucceeded {
		h.t.Fatalf("build: %s (%s)", got.Status, got.Error)
	}
	metrics(
		"aifolio_builds_queued 0",
		"aifolio_builds_running 0",
		"aifolio_queue_oldest_queued_age_seconds 0",
		`aifolio_renders_total{outcome="succeeded"} 1`,
		`aifolio_render_duration_seconds_count{outcome="succeeded"} 1`,
		"aifolio_published_page_bytes_count 1",
	)
	// A render that fails is one failure, however many parties notice it.
	res, rpcErr = h.tool("publish_artifact", h.publishArgs("metrics-fail", "# Сломается\n\nFAIL-RENDER\n"))
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	out = h.decode(res)
	if got := h.settle(out.Build.BuildID); got.Status != domain.BuildFailed {
		h.t.Fatalf("the marker did not fail the render: %s (%s)", got.Status, got.Error)
	}
	metrics(`aifolio_renders_total{outcome="failed"} 1`)
	// An html artifact publishes without a render: a page size, no render.
	res, rpcErr = h.tool("publish_artifact", map[string]any{"format": "html", "idempotency_key": "metrics-html", "title": "Страница", "wait_seconds": 0,
		"content": "<!DOCTYPE html><html><head><title>Страница</title></head><body><p>Текст</p></body></html>"})
	if rpcErr != nil {
		h.t.Fatal(rpcErr)
	}
	h.decode(res)
	metrics("aifolio_published_page_bytes_count 2", `aifolio_renders_total{outcome="succeeded"} 1`)
}

func (h *harness) metricsBody() string {
	h.t.Helper()
	_, _, body := h.do("GET", "/metrics", "", nil, nil)
	return body
}

// Limits are per client per window, by surface: the login forms by address,
// the MCP endpoint and the API by connection once authenticated, by address
// otherwise. A client over the limit gets 429 with Retry-After; the metrics
// show how many clients the limiter can tell apart.
func TestRateLimits(t *testing.T) {
	clock := time.Date(2026, 12, 18, 10, 0, 30, 0, time.UTC)
	h := newHarnessClock(t, func(c *config.Config) {
		c.Auth.LoginProviders = []string{"password"}
		c.RateLimit = config.RateLimitConfig{Window: time.Minute, Login: 2, MCP: 3, API: 2}
	}, func() time.Time { return clock })
	ctx := context.Background()
	// Login: two attempts go through (and fail), the third is refused by the limiter.
	b := h.browser()
	_, _, page := h.send(b, "GET", "/login", nil)
	csrf := hiddenValue(page, "_csrf")
	for i := 0; i < 2; i++ {
		if status, _, _ := h.send(b, "POST", "/login/password", url.Values{"email": {"x@example.com"}, "password": {"wrong"}, "_csrf": {csrf}}); status != http.StatusUnauthorized {
			h.t.Fatalf("attempt %d: %d, want 401 (a refused login)", i, status)
		}
	}
	status, head, page := h.send(b, "POST", "/login/password", url.Values{"email": {"x@example.com"}, "password": {"wrong"}, "_csrf": {csrf}})
	if status != http.StatusTooManyRequests || head.Get("Retry-After") == "" || !strings.Contains(page, "Слишком много попыток") {
		h.t.Fatalf("third attempt: %d retry-after=%q", status, head.Get("Retry-After"))
	}
	// MCP: three calls per connection, then 429 as JSON with Retry-After.
	for i := 0; i < 3; i++ {
		if status, _, _ := h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": i, "method": "tools/list"}, nil); status != http.StatusOK {
			h.t.Fatalf("mcp call %d: %d", i, status)
		}
	}
	status, head, body := h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list"}, nil)
	if status != http.StatusTooManyRequests || head.Get("Retry-After") == "" || !strings.Contains(body, `"rate_limited"`) {
		h.t.Fatalf("mcp over the limit: %d retry-after=%q body=%s", status, head.Get("Retry-After"), body)
	}
	// Another connection of the same user has its own budget.
	other, _, err := h.app.Accounts.CreatePAT(ctx, h.user.ID, "other", 24*time.Hour, "cli")
	if err != nil {
		h.t.Fatal(err)
	}
	if status, _, _ := h.do("POST", "/mcp", other, map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/list"}, nil); status != http.StatusOK {
		h.t.Fatalf("another connection: %d, want 200", status)
	}
	// The API is a surface of its own.
	for i := 0; i < 2; i++ {
		if status, _, _ := h.do("GET", "/api/v1/artifacts", h.token, nil, nil); status != http.StatusOK {
			h.t.Fatalf("api call %d: %d", i, status)
		}
	}
	if status, head, _ := h.do("GET", "/api/v1/artifacts", h.token, nil, nil); status != http.StatusTooManyRequests || head.Get("Retry-After") == "" {
		h.t.Fatalf("api over the limit: %d", status)
	}
	// Without a token the requests are 401 — and counted by address, so
	// guessing tokens is bounded too.
	for i := 0; i < 3; i++ {
		if status, _, _ := h.do("POST", "/mcp", "", map[string]any{"jsonrpc": "2.0", "id": i, "method": "tools/list"}, nil); status != http.StatusUnauthorized {
			h.t.Fatalf("anonymous mcp call %d: %d, want 401", i, status)
		}
	}
	if status, _, _ := h.do("POST", "/mcp", "", map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list"}, nil); status != http.StatusTooManyRequests {
		h.t.Fatalf("anonymous mcp over the limit: %d, want 429", status)
	}
	// The metrics show the clients the limiter tracks per scope.
	_, _, metrics := h.do("GET", "/metrics", "", nil, nil)
	for _, want := range []string{`aifolio_ratelimit_clients{scope="login"} 1`, `aifolio_ratelimit_clients{scope="mcp"} 3`, `aifolio_ratelimit_clients{scope="api"} 1`} {
		if !strings.Contains(metrics, want) {
			h.t.Fatalf("metrics lack %s", want)
		}
	}
}
