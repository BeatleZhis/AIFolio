// Package api serves the machine-facing HTTP surface: MCP, the JSON API for
// scripts, the internal transfer endpoints and health.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/ratelimit"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Deps struct {
	Cfg       *config.Config
	Svc       *artifacts.Service
	Verifiers auth.TokenVerifier
	MCP       http.Handler
	// OAuthIssuer is the authorization server advertised to MCP clients; empty disables discovery.
	OAuthIssuer string
	OAuthScopes []string
	// Metrics serves GET /metrics; nil falls back to the default registry.
	Metrics http.Handler
	// Limit bounds requests per client on the MCP endpoint and the API; nil
	// means no limits.
	Limit *ratelimit.Limiter
}

type API struct{ d Deps }

// New binds the dependencies.
func New(d Deps) *API { return &API{d: d} }

// Register mounts every machine-facing route. ready is probed by /readyz.
func (a *API) Register(mux *http.ServeMux, ready func() error) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := a.d.Svc.Ready(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "reason": err.Error()})
			return
		}
		if ready != nil {
			if err := ready(); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "reason": err.Error()})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	if a.d.Metrics == nil {
		a.d.Metrics = promhttp.Handler()
	}
	mux.Handle("GET /metrics", a.d.Metrics)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", a.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.resourceMetadata)

	mux.Handle("POST /mcp", a.authenticated(a.d.MCP))
	mux.Handle("POST /mcp/", a.authenticated(a.d.MCP))

	mux.Handle("POST /api/v1/artifacts", a.authenticatedFunc(ratelimit.ScopeAPI, a.publish))
	mux.Handle("PUT /api/v1/artifacts/{id}", a.authenticatedFunc(ratelimit.ScopeAPI, a.update))
	mux.Handle("GET /api/v1/artifacts", a.authenticatedFunc(ratelimit.ScopeAPI, a.list))
	mux.Handle("GET /api/v1/artifacts/{id}", a.authenticatedFunc(ratelimit.ScopeAPI, a.get))
	mux.Handle("GET /api/v1/artifacts/{id}/revisions", a.authenticatedFunc(ratelimit.ScopeAPI, a.revisions))
	mux.Handle("POST /api/v1/artifacts/{id}/rollback", a.authenticatedFunc(ratelimit.ScopeAPI, a.rollback))
	mux.Handle("POST /api/v1/artifacts/{id}/restore", a.authenticatedFunc(ratelimit.ScopeAPI, a.restore))
	mux.Handle("DELETE /api/v1/artifacts/{id}", a.authenticatedFunc(ratelimit.ScopeAPI, a.remove))
	mux.Handle("GET /api/v1/builds/{id}", a.authenticatedFunc(ratelimit.ScopeAPI, a.build))

	// Transfer endpoints: capability tokens, never agent or user credentials.
	mux.HandleFunc("GET /internal/builds/{id}/source", a.transferSource)
	mux.Handle("PUT /internal/builds/{id}/result", a.d.Svc.BodyLimit(a.d.Cfg.Limits.MaxHTMLBytes, http.HandlerFunc(a.transferResult)))
	mux.HandleFunc("POST /internal/builds/{id}/error", a.transferError)
}

// authenticated resolves the bearer token into a principal before handing the
// request to the MCP endpoint.
func (a *API) authenticated(next http.Handler) http.Handler {
	return a.authenticatedFunc(ratelimit.ScopeMCP, func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
	})
}

// authenticatedFunc is the same for the HTTP API.
func (a *API) authenticatedFunc(scope string, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p *auth.Principal
		if token, ok := auth.BearerToken(r); ok && a.d.Verifiers != nil {
			var err error
			p, err = a.d.Verifiers.Verify(r.Context(), token)
			if err != nil {
				if !errors.Is(err, auth.ErrUnauthorized) {
					slog.ErrorContext(r.Context(), "token verification failed", "err", err)
				}
				p = nil
			}
		}
		// Every request counts, token or not: guessing tokens is bounded too.
		// An authenticated client is counted by its connection, the rest by address.
		if a.d.Limit != nil {
			if err := a.d.Limit.Allow(r.Context(), scope, ratelimit.Key(p, a.d.Limit.Client(r))); err != nil {
				writeError(w, r, err)
				return
			}
		}
		if p == nil {
			a.unauthorized(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

// unauthorized names the resource metadata, as MCP clients expect on a 401.
func (a *API) unauthorized(w http.ResponseWriter) {
	challenge := `Bearer realm="aifolio"`
	if a.d.OAuthIssuer != "" {
		challenge += `, resource_metadata="` + a.d.Cfg.PublicBaseURL + `/.well-known/oauth-protected-resource/mcp"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized", "message": "a valid bearer token is required"})
}

// resourceMetadata implements RFC 9728 so an MCP client can find the IdP.
func (a *API) resourceMetadata(w http.ResponseWriter, _ *http.Request) {
	servers := []string{}
	if a.d.OAuthIssuer != "" {
		servers = append(servers, a.d.OAuthIssuer)
	}
	scopes := a.d.OAuthScopes
	if len(scopes) == 0 {
		scopes = []string{"openid", "profile", "email"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 a.d.Cfg.PublicBaseURL + "/mcp",
		"authorization_servers":    servers,
		"bearer_methods_supported": []string{"POST"},
		"scopes_supported":         scopes,
	})
}

// ---- JSON API ----

type publishRequest struct {
	Content        string `json:"content"`
	ContentBase64  string `json:"content_base64,omitempty"`
	Format         string `json:"format"`
	Title          string `json:"title,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	ArtifactID     string `json:"artifact_id,omitempty"`
	BaseVersion    int64  `json:"base_version,omitempty"`
	WaitSeconds    *int   `json:"wait_seconds,omitempty"`
}

type publishResponse struct {
	Artifact artifacts.ArtifactInfo `json:"artifact"`
	Build    artifacts.BuildInfo    `json:"build"`
	Reused   bool                   `json:"reused"`
}

func (a *API) principal(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		a.unauthorized(w)
		return nil, false
	}
	return p, true
}

func (a *API) publish(w http.ResponseWriter, r *http.Request) {
	a.publishWith(w, r, "")
}

func (a *API) update(w http.ResponseWriter, r *http.Request) {
	a.publishWith(w, r, r.PathValue("id"))
}

// readSubmission accepts JSON (text or base64 body) or multipart (a file).
func (a *API) readSubmission(w http.ResponseWriter, r *http.Request) (artifacts.PublishInput, int, error) {
	max := a.d.Cfg.Limits.MaxSourceBytes + (1 << 20)
	ct := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	in := artifacts.PublishInput{Source: artifacts.Source{Format: domain.FormatMarkdown}}
	wait := 0
	switch mediaType {
	case "multipart/form-data":
		r.Body = http.MaxBytesReader(w, r.Body, max+(32<<20))
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			return in, wait, domain.E(domain.KindInvalid, "could not read the multipart form: %v", err)
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			return in, waitFor(r), domain.Badf("multipart field file is required")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, max))
		if err != nil || int64(len(data)) > a.d.Cfg.Limits.MaxSourceBytes {
			return in, waitFor(r), domain.E(domain.KindInvalid, "upload exceeds %d MiB", a.d.Cfg.Limits.MaxSourceBytes>>20)
		}
		format := r.FormValue("format")
		if format == "" {
			format = formatFromName(header.Filename)
		}
		in.Source = artifacts.Source{Filename: path.Base(header.Filename), Data: data, Format: domain.Format(format)}
		in.Title, in.IdempotencyKey = r.FormValue("title"), r.FormValue("idempotency_key")
		in.ArtifactID, in.BaseVersion = r.FormValue("artifact_id"), atoi64(r.FormValue("base_version"))
		if in.BaseVersion == 0 {
			in.BaseVersion = versionOf(r)
		}
		if key := r.Header.Get("Idempotency-Key"); in.IdempotencyKey == "" {
			in.IdempotencyKey = key
		}
		if in.ArtifactID == "" {
			in.ArtifactID = r.PathValue("id")
		}
		return in, atoi(r.FormValue("wait_seconds")), nil
	default:
		var req publishRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, max+base64Overhead(max)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return in, wait, domain.E(domain.KindInvalid, "invalid JSON body: %v", err)
		}
		if req.Content == "" && req.ContentBase64 != "" {
			data, err := base64.StdEncoding.DecodeString(req.ContentBase64)
			if err != nil {
				return in, wait, domain.Badf("content_base64 is not valid base64")
			}
			in.Source.Data = data
		} else {
			in.Source.Data = []byte(req.Content)
		}
		in.Source.Format = domain.Format(req.Format)
		in.Title, in.IdempotencyKey = req.Title, req.IdempotencyKey
		if key := r.Header.Get("Idempotency-Key"); in.IdempotencyKey == "" {
			in.IdempotencyKey = key
		}
		if req.ArtifactID == "" {
			req.ArtifactID = r.PathValue("id")
		}
		in.ArtifactID, in.BaseVersion = req.ArtifactID, req.BaseVersion
		if in.BaseVersion == 0 {
			in.BaseVersion = versionOf(r)
		}
		if req.WaitSeconds != nil {
			wait = *req.WaitSeconds
		}
		return in, wait, nil
	}
}

func base64Overhead(n int64) int64 { return n/3 + 4096 }
func atoi(s string) int            { n, _ := strconv.Atoi(s); return n }
func atoi64(s string) int64        { n, _ := strconv.ParseInt(s, 10, 64); return n }
func waitFor(r *http.Request) int  { return atoi(r.FormValue("wait_seconds")) }

// formatFromName infers the format of an uploaded file.
func formatFromName(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".qmd":
		return string(domain.FormatQuarto)
	case ".html", ".htm":
		return string(domain.FormatHTML)
	default:
		return string(domain.FormatMarkdown)
	}
}

func (a *API) publishWith(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	in, wait, err := a.readSubmission(w, r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if in.ArtifactID == "" {
		in.ArtifactID = id
	}
	in.Principal = p
	res, err := a.d.Svc.Publish(r.Context(), in)
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusAccepted
	switch {
	case res.Reused:
		status = http.StatusOK
	case res.Build.Status.Terminal():
		status = http.StatusCreated
	case wait > 0:
		timeout := time.Duration(min(wait, 120)) * time.Second
		if _, err := a.d.Svc.Wait(r.Context(), res.Build.ID, timeout); err != nil && r.Context().Err() != nil {
			writeError(w, r, r.Context().Err())
			return
		}
	}
	a.writePublished(w, r, status, p, res)
}

func (a *API) writePublished(w http.ResponseWriter, r *http.Request, status int, p *auth.Principal, res *artifacts.Published) {
	info, _, err := a.d.Svc.GetArtifact(r.Context(), p, res.Artifact.ID, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	build, err := a.d.Svc.BuildStatus(r.Context(), res.Build.ID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, status, publishResponse{Artifact: info, Build: build, Reused: res.Reused})
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	items, err := a.d.Svc.ListArtifacts(r.Context(), p, atoi(r.URL.Query().Get("limit")), atoi(r.URL.Query().Get("offset")))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": items})
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	withContent := r.URL.Query().Get("include_content") == "true"
	info, content, err := a.d.Svc.GetArtifact(r.Context(), p, r.PathValue("id"), withContent)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(info.Version, 10)+`"`)
	body := map[string]any{"artifact": info}
	if withContent {
		body["content"] = string(content)
	}
	writeJSON(w, http.StatusOK, body)
}

func (a *API) revisions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	items, err := a.d.Svc.Revisions(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": items})
}

func (a *API) build(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	info, err := a.d.Svc.GetBuild(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// versionOf reads the If-Match header: `"<version>"`.
func versionOf(r *http.Request) int64 {
	v := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`)
	return atoi64(v)
}

func (a *API) rollback(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	var body struct {
		BuildID string `json:"build_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, r, domain.Badf("body must be {\"build_id\": \"...\"}"))
		return
	}
	info, err := a.d.Svc.Rollback(r.Context(), p, r.PathValue("id"), body.BuildID, versionOf(r))
	a.answerMutation(w, r, info, err)
}

func (a *API) remove(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	info, err := a.d.Svc.Delete(r.Context(), p, r.PathValue("id"), versionOf(r))
	a.answerMutation(w, r, info, err)
}

func (a *API) restore(w http.ResponseWriter, r *http.Request) {
	p, ok := a.principal(w, r)
	if !ok {
		return
	}
	info, err := a.d.Svc.Restore(r.Context(), p, r.PathValue("id"), versionOf(r), a.d.Cfg.Retention.ClosedArtifacts)
	a.answerMutation(w, r, info, err)
}

func (a *API) answerMutation(w http.ResponseWriter, r *http.Request, info artifacts.ArtifactInfo, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifact": info})
}

// ---- transfer endpoints ----

func (a *API) transferToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	token, ok := auth.BearerToken(r)
	if !ok {
		writeError(w, r, domain.E(domain.KindUnauthorized, "a build capability is required"))
		return "", false
	}
	return token, true
}

func (a *API) transferSource(w http.ResponseWriter, r *http.Request) {
	token, ok := a.transferToken(w, r)
	if !ok {
		return
	}
	data, err := a.d.Svc.FetchSource(r.Context(), r.PathValue("id"), token)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

func (a *API) transferResult(w http.ResponseWriter, r *http.Request) {
	token, ok := a.transferToken(w, r)
	if !ok {
		return
	}
	page, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, r, domain.E(domain.KindInvalid, "could not read the result"))
		return
	}
	info, err := a.d.Svc.PutResult(r.Context(), r.PathValue("id"), token, page)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (a *API) transferError(w http.ResponseWriter, r *http.Request) {
	token, ok := a.transferToken(w, r)
	if !ok {
		return
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&body); err != nil {
		writeError(w, r, domain.Badf("body must be {\"error\": \"...\"}"))
		return
	}
	if err := a.d.Svc.PutError(r.Context(), r.PathValue("id"), token, body.Error); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "failed"})
}

// ---- helpers ----

func contextOf() context.Context { return context.Background() }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError maps domain errors onto status codes and a stable JSON shape.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	e, ok := domain.As(err)
	if !ok {
		if r != nil && r.Context().Err() != nil {
			writeJSON(w, 499, map[string]string{"error": "cancelled", "message": "the request was cancelled"})
			return
		}
		slog.ErrorContext(contextOf(), "request failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal", "message": "the request could not be completed"})
		return
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(e.RetryAfter.Seconds())))
	}
	writeJSON(w, domain.HTTPStatus(err), map[string]string{"error": string(e.Kind), "message": e.Message})
}
