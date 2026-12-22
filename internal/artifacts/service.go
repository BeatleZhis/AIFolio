// Package artifacts implements the publish pipeline: the use cases shared by
// the HTTP API, the MCP tool surface, the worker and the transfer endpoints.
package artifacts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/build"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/render"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

// Deps are the service's collaborators and bounds.
type Deps struct {
	Store  store.Store
	Bodies *store.Bodies
	Limits domain.Limits
	// BaseURL is the origin public document links point at.
	BaseURL        string
	TransferSecret string
	// TotalDeadline bounds how long a running build's capability stays valid.
	TotalDeadline time.Duration
	MaxUnpack     int64
	MaxFiles      int
	Now           func() time.Time
	// Metrics hears about finished renders and published pages; nil is fine.
	Metrics Observer
}

// Outcomes of a build as reported to an Observer; they are the values of the
// outcome label.
const (
	OutcomeSucceeded = "succeeded"
	OutcomeFailed    = "failed"
	OutcomeCancelled = "cancelled"
)

// Observer is what the service reports about its work: a build's outcome and
// duration, and the size of a page that became public. The metrics recorder
// implements it; a nil Observer is replaced by a silent one.
type Observer interface {
	RenderDone(outcome string, took time.Duration)
	Published(size int64)
}

type silentObserver struct{}

func (silentObserver) RenderDone(string, time.Duration) {}
func (silentObserver) Published(int64)                  {}

func (d Deps) observer() Observer {
	if d.Metrics == nil {
		return silentObserver{}
	}
	return d.Metrics
}

type Service struct {
	d Deps
}

// New fills defaults and returns the service.
func New(d Deps) *Service {
	if d.MaxUnpack == 0 {
		d.MaxUnpack = 100 << 20
	}
	if d.MaxFiles == 0 {
		d.MaxFiles = 500
	}
	if d.TotalDeadline == 0 {
		d.TotalDeadline = 10 * time.Minute
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d}
}

func (s *Service) now() time.Time { return s.d.Now().UTC() }

// Limits exposes the configured quotas.
func (s *Service) Limits() domain.Limits { return s.d.Limits }

func (s *Service) renderLimits() render.Limits {
	return render.Limits{MaxUpload: s.d.Limits.MaxSourceBytes, MaxUnpack: s.d.MaxUnpack, MaxFiles: s.d.MaxFiles, MaxHTML: s.d.Limits.MaxHTMLBytes}
}

// Source is what an agent submits.
type Source struct {
	// Filename decides how a ZIP upload is treated; text publishes may leave it empty.
	Filename string
	Data     []byte
	Format   domain.Format
}

// PublishInput creates or updates an artifact.
type PublishInput struct {
	Principal      *auth.Principal
	Source         Source
	Title          string
	IdempotencyKey string
	// ArtifactID and BaseVersion turn a publish into an update.
	ArtifactID  string
	BaseVersion int64
}

// Published is the outcome: the artifact, its newest build and whether an
// earlier identical request had already produced it.
type Published struct {
	Artifact *domain.Artifact
	Build    *domain.Build
	Reused   bool
}

func hashBytes(parts ...[]byte) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) sourceKey(artifactID, buildID, ext string) string {
	return fmt.Sprintf("documents/%s/%s/source.%s", artifactID, buildID, ext)
}

func (s *Service) resultKey(buildID string) string { return "results/" + buildID + "/index.html" }

func quota(format string, args ...any) error {
	return &domain.Error{Kind: domain.KindQuota, Message: fmt.Sprintf(format, args...)}
}

func versionConflict(current int64) error {
	return domain.E(domain.KindVersionConflict, "artifact changed; current version is %d", current)
}

// owned loads an artifact the principal may manage, hiding anyone else's.
// ownedIncludingClosed is owned without the closed-link check.
func ownedIncludingClosed(ctx context.Context, q *store.Q, p *auth.Principal, id string) (*domain.Artifact, error) {
	a, err := q.GetArtifact(ctx, id)
	if err != nil {
		if domain.IsKind(err, domain.KindNotFound) {
			return nil, domain.NotFound("artifact")
		}
		return nil, err
	}
	if a.OwnerID != p.UserID {
		return nil, domain.NotFound("artifact")
	}
	return a, nil
}

func owned(ctx context.Context, q *store.Q, p *auth.Principal, id string) (*domain.Artifact, error) {
	a, err := q.GetArtifact(ctx, id)
	if err != nil {
		if domain.IsKind(err, domain.KindNotFound) {
			return nil, domain.NotFound("artifact")
		}
		return nil, err
	}
	if a.DeletedAt != nil || a.OwnerID != p.UserID {
		return nil, domain.NotFound("artifact")
	}
	return a, nil
}

// stale explains a failed compare-and-set by re-reading the artifact.
func stale(ctx context.Context, q *store.Q, p *auth.Principal, id string) error {
	a, err := owned(ctx, q, p, id)
	if err != nil {
		return err
	}
	return versionConflict(a.Version)
}

// Publish validates and stores a submission and enqueues its build. An HTML
// page is published at once; markdown and qmd are rendered asynchronously.
func (s *Service) Publish(ctx context.Context, in PublishInput) (*Published, error) {
	p := in.Principal
	if p == nil || p.UserID == "" || p.ConnectionID == "" {
		return nil, domain.E(domain.KindForbidden, "publishing requires an authenticated agent connection")
	}
	if in.IdempotencyKey == "" || len(in.IdempotencyKey) > 128 {
		return nil, domain.Badf("idempotency_key (1..128 characters) is required")
	}
	format := in.Source.Format
	if format == "" {
		// Omitted means "keep the current format" for an update, markdown otherwise.
		format = domain.FormatMarkdown
		if in.ArtifactID != "" {
			current, _, err := s.GetArtifact(ctx, p, in.ArtifactID, false)
			if err != nil {
				return nil, err
			}
			format = current.Format
		}
	}
	if _, err := domain.ParseFormat(string(format)); err != nil {
		return nil, err
	}
	name := in.Source.Filename
	if name == "" {
		name = "document.md"
		if format == domain.FormatQuarto {
			name = "document.qmd"
		}
	}
	normalized, err := normalizeSource(format, name, in.Source.Data, s.renderLimits())
	if err != nil {
		return nil, err
	}
	title := clip(strings.TrimSpace(in.Title), 200)
	if title == "" && format != domain.FormatHTML {
		title = render.PackageTitle(normalized)
	}
	if title == "" {
		title = "Untitled"
	}

	idem := hashBytes([]byte(p.ConnectionID), []byte(in.IdempotencyKey))
	requestHash := hashBytes(normalized, []byte(title), []byte(in.ArtifactID))
	now := s.now()
	out := &Published{}
	external := false
	var pruned []domain.Build
	var published int64

	err = s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		prev, err := q.BuildByIdempotency(ctx, idem)
		if err == nil {
			if prev.RequestHash != requestHash {
				return domain.E(domain.KindConflict, "idempotency key was already used for another request")
			}
			a, err := q.GetArtifact(ctx, prev.ArtifactID)
			if err != nil {
				return err
			}
			*out = Published{Artifact: a, Build: prev, Reused: true}
			return nil
		}
		if !domain.IsKind(err, domain.KindNotFound) {
			return err
		}
		queued, err := q.CountBuildsByStatus(ctx, domain.BuildQueued)
		if err != nil {
			return err
		}
		staging, err := q.CountBuildsByStatus(ctx, domain.BuildStaging)
		if err != nil {
			return err
		}
		if int(queued+staging) >= s.d.Limits.MaxQueued {
			e := domain.E(domain.KindBusy, "build queue is full")
			e.RetryAfter = s.d.Limits.RetryAfter
			return e
		}

		b := &domain.Build{ID: domain.NewID(), Status: domain.BuildQueued, SHA256: hashBytes(normalized), Idempotency: idem, RequestHash: requestHash, CreatedAt: now}
		var a *domain.Artifact
		if in.ArtifactID != "" {
			if a, err = owned(ctx, q, p, in.ArtifactID); err != nil {
				return err
			}
			if in.BaseVersion <= 0 {
				return domain.E(domain.KindPrecondition, "base_version is required: call get_artifact for the current version")
			}
			if a.Version != in.BaseVersion {
				return versionConflict(a.Version)
			}
			var newTitle *string
			if strings.TrimSpace(in.Title) != "" {
				newTitle = &title
			}
			if err := q.ReviseArtifact(ctx, a.ID, a.Version, b.ID, newTitle, now); err != nil {
				if errors.Is(err, store.ErrNotApplied) {
					return stale(ctx, q, p, a.ID)
				}
				return err
			}
			// A revision's source counts against the quota exactly like the
			// first publication's; the rendered page is charged when it lands.
			if ok, err := q.AddUserBytes(ctx, p.UserID, int64(len(normalized)), s.d.Limits.MaxBytesPerUser); err != nil {
				return err
			} else if !ok {
				return quota("storage limit exceeded")
			}
			a.Version++
			a.DesiredBuildID = &b.ID
			a.UpdatedAt = now
			if newTitle != nil {
				a.Title = title
			}
		} else {
			n, err := q.CountArtifacts(ctx, p.UserID)
			if err != nil {
				return err
			}
			if n >= s.d.Limits.MaxArtifactsPerUser {
				return quota("artifact limit of %d reached", s.d.Limits.MaxArtifactsPerUser)
			}
			a = &domain.Artifact{ID: domain.NewID(), OwnerID: p.UserID, ConnectionID: p.ConnectionID, Title: title,
				Format: format, Visibility: domain.VisibilityLink, Version: 1, DesiredBuildID: &b.ID, CreatedAt: now, UpdatedAt: now}
			if err := q.InsertArtifact(ctx, a); err != nil {
				return err
			}
			if ok, err := q.AddUserBytes(ctx, p.UserID, int64(len(normalized)), s.d.Limits.MaxBytesPerUser); err != nil {
				return err
			} else if !ok {
				return quota("storage limit exceeded")
			}
		}
		b.ArtifactID = a.ID
		switch {
		case format == domain.FormatHTML:
			// Nothing to render: the validated page is the publication.
			key, inline, err := s.d.Bodies.Put(ctx, s.resultKey(b.ID), normalized)
			if err != nil {
				return err
			}
			finished := now
			b.Status, b.FinishedAt = domain.BuildSucceeded, &finished
			b.SourceKey, b.SourceInline, b.SourceSize = key, inline, int64(len(normalized))
			b.HTMLKey, b.HTMLInline, b.HTMLSize = key, inline, int64(len(normalized))
			if err := q.InsertBuild(ctx, b); err != nil {
				return err
			}
			published = int64(len(normalized))
			if _, err := q.PublishIfDesired(ctx, b.ID, b.HTMLSize, now); err != nil {
				return err
			}
			fresh, err := q.GetArtifact(ctx, a.ID)
			if err != nil {
				return err
			}
			a = fresh
			// The limit is enforced at the moment a revision lands.
			if pruned, err = s.pruneRevisions(ctx, q, a); err != nil {
				return err
			}
		case len(normalized) <= s.d.Bodies.InlineMax:
			b.SourceInline, b.SourceSize = normalized, int64(len(normalized))
			if err := q.InsertBuild(ctx, b); err != nil {
				return err
			}
		default:
			// Too large for the row: the row goes first, the blob follows, and
			// only then does the build become visible to the worker.
			b.Status = domain.BuildStaging
			if err := q.InsertBuild(ctx, b); err != nil {
				return err
			}
			external = true
		}
		*out = Published{Artifact: a, Build: b}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.dropBodies(ctx, pruned)
	if published > 0 {
		s.d.observer().Published(published)
	}
	if !external {
		return out, nil
	}
	ext := "qmd"
	key := s.sourceKey(out.Artifact.ID, out.Build.ID, ext)
	if _, err := s.d.Bodies.Blobs.Put(ctx, key, bytes.NewReader(normalized)); err != nil {
		s.abandonStaging(ctx, out, int64(len(normalized)))
		return nil, err
	}
	err = s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		return q.AttachSource(ctx, out.Build.ID, key, nil, int64(len(normalized)))
	})
	if err != nil {
		s.abandonStaging(ctx, out, int64(len(normalized)))
		return nil, err
	}
	out.Build.Status = domain.BuildQueued
	out.Build.SourceKey, out.Build.SourceSize = key, int64(len(normalized))
	return out, nil
}

// abandonStaging fails a build whose source could not be stored and refunds the quota.
func (s *Service) abandonStaging(ctx context.Context, out *Published, size int64) {
	now := s.now()
	msg := "the source could not be stored"
	_ = s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		_, _ = q.AddUserBytes(ctx, out.Artifact.OwnerID, -size, 0)
		_ = q.SetBuildState(ctx, out.Build.ID, domain.BuildStaging, domain.BuildFailed, nil, &now, msg)
		return nil
	})
	out.Build.Status, out.Build.Error = domain.BuildFailed, msg
}

func normalizeSource(format domain.Format, name string, data []byte, l render.Limits) ([]byte, error) {
	var (
		source []byte
		err    error
	)
	switch format {
	case domain.FormatHTML:
		source, err = render.NormalizeHTML(data, l)
	case domain.FormatMarkdown, domain.FormatQuarto:
		source, err = render.Normalize(name, data, l)
	default:
		return nil, domain.Badf("unknown format %q: expected markdown, qmd or html", format)
	}
	if err != nil {
		var inv *render.InvalidSource
		if errors.As(err, &inv) {
			return nil, domain.Badf("%s", inv.Reason)
		}
		return nil, err
	}
	return source, nil
}

// clip truncates a UTF-8 string to at most n bytes on a rune boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	for len(cut) > 0 && cut[len(cut)-1]&0xC0 == 0x80 {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// ---- retention ----

// storedBytes is a build's share of its owner's quota; the rule lives on the
// entity so the maintenance pass returns exactly what was charged.
func storedBytes(b *domain.Build) int64 { return b.StoredBytes() }

// pruneRevisions enforces the per-artifact revision limit once a revision has
// been attached: the newest N keep their content, the published one always
// does, and older ones become tombstones. It returns the cleared builds so
// their blobs can be deleted once the transaction has committed.
func (s *Service) pruneRevisions(ctx context.Context, q *store.Q, a *domain.Artifact) ([]domain.Build, error) {
	limit := s.d.Limits.MaxVersionsPerArtifact
	if limit <= 0 {
		return nil, nil
	}
	// A margin lets a lowered limit converge in one pass instead of one
	// revision per new build.
	rows, err := q.ListSucceededBuilds(ctx, a.ID, limit+64)
	if err != nil {
		return nil, err
	}
	var cleared []domain.Build
	for i := limit; i < len(rows); i++ {
		if a.PublishedBuildID != nil && *a.PublishedBuildID == rows[i].ID {
			continue
		}
		full, err := q.GetBuild(ctx, rows[i].ID)
		if err != nil {
			return nil, err
		}
		if err := q.ClearBuildBodies(ctx, full.ID); err != nil {
			return nil, err
		}
		if _, err := q.AddUserBytes(ctx, a.OwnerID, -storedBytes(full), 0); err != nil {
			return nil, err
		}
		full.Status = domain.BuildPruned
		cleared = append(cleared, *full)
	}
	return cleared, nil
}

// dropBodies deletes the external bodies of cleared builds. A failure leaves
// an orphan for the storage janitor; it never blocks the publish that
// triggered the pruning.
func (s *Service) dropBodies(ctx context.Context, cleared []domain.Build) {
	for i := range cleared {
		for _, key := range []string{cleared[i].SourceKey, cleared[i].HTMLKey} {
			if key == "" {
				continue
			}
			if err := s.d.Bodies.Delete(ctx, key); err != nil {
				slog.WarnContext(ctx, "could not delete a pruned body", "key", key, "err", err)
			}
		}
	}
}

// ---- views ----

// BuildInfo is the wire form of a build.
type BuildInfo struct {
	BuildID    string             `json:"build_id" jsonschema:"Build identifier; poll it with get_build."`
	ArtifactID string             `json:"artifact_id"`
	Status     domain.BuildStatus `json:"status" jsonschema:"queued | running | succeeded | failed | cancelled | pruned (an old revision whose content the revision limit removed)"`
	Published  bool               `json:"published" jsonschema:"True when this build is what the public link serves."`
	Error      string             `json:"error,omitempty" jsonschema:"Failure reason; shown only for failed builds."`
	CreatedAt  string             `json:"created_at"`
	FinishedAt string             `json:"finished_at,omitempty"`
}

// ArtifactInfo is the wire form of an artifact.
type ArtifactInfo struct {
	ArtifactID  string            `json:"artifact_id"`
	Title       string            `json:"title" jsonschema:"Pass this as base_version when updating."`
	Format      domain.Format     `json:"format"`
	Visibility  domain.Visibility `json:"visibility"`
	Version     int64             `json:"version" jsonschema:"Current version; required as base_version for updates, rollback, delete and restore."`
	URL         string            `json:"url" jsonschema:"Public link; it serves the published build."`
	Published   bool              `json:"published"`
	ByteSize    int64             `json:"byte_size" jsonschema:"Size of the published page in bytes."`
	LatestBuild *BuildInfo        `json:"latest_build,omitempty" jsonschema:"Newest accepted build, which may still be rendering."`
	// Deleted is set when the public link is closed and the artifact is kept
	// only for the recovery period. The dashboard shows such artifacts; the
	// MCP tools do not.
	Deleted   bool   `json:"deleted,omitempty" jsonschema:"The public link is closed; the artifact is kept for the recovery period."`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func stamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func buildView(b *domain.Build, a *domain.Artifact) BuildInfo {
	return BuildInfo{BuildID: b.ID, ArtifactID: b.ArtifactID, Status: b.Status, Published: a != nil && a.PublishedBuildID != nil && *a.PublishedBuildID == b.ID && a.DeletedAt == nil,
		Error: b.Error, CreatedAt: stamp(&b.CreatedAt), FinishedAt: stamp(b.FinishedAt)}
}

func artifactView(base string, a *domain.Artifact, latest *domain.Build) ArtifactInfo {
	info := ArtifactInfo{ArtifactID: a.ID, Title: a.Title, Format: a.Format, Visibility: a.Visibility, Version: a.Version, URL: a.URL(base),
		Published: a.PublishedBuildID != nil && a.DeletedAt == nil, Deleted: a.DeletedAt != nil, ByteSize: a.PublishedByteSize,
		CreatedAt: stamp(&a.CreatedAt), UpdatedAt: stamp(&a.UpdatedAt)}
	if latest != nil {
		v := buildView(latest, a)
		info.LatestBuild = &v
	}
	return info
}

// view loads the artifact's newest build and renders both.
func (s *Service) view(ctx context.Context, q *store.Q, a *domain.Artifact) (ArtifactInfo, error) {
	var latest *domain.Build
	if a.DesiredBuildID != nil {
		b, err := q.GetBuildMeta(ctx, *a.DesiredBuildID)
		if err != nil {
			if !domain.IsKind(err, domain.KindNotFound) {
				return ArtifactInfo{}, err
			}
		} else {
			latest = b
		}
	}
	return artifactView(s.d.BaseURL, a, latest), nil
}

// GetArtifact returns an artifact the principal owns, with its published page on request.
func (s *Service) GetArtifact(ctx context.Context, p *auth.Principal, id string, withContent bool) (ArtifactInfo, []byte, error) {
	var info ArtifactInfo
	var content []byte
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		a, err := owned(ctx, q, p, id)
		if err != nil {
			return err
		}
		if info, err = s.view(ctx, q, a); err != nil {
			return err
		}
		if withContent && a.PublishedBuildID != nil {
			b, err := q.GetBuild(ctx, *a.PublishedBuildID)
			if err != nil {
				return err
			}
			if content, err = s.d.Bodies.Get(ctx, b.HTMLKey, b.HTMLInline); err != nil {
				return err
			}
		}
		return nil
	})
	return info, content, err
}

// ListArtifacts lists the principal's artifacts, newest first.
// ListArtifactsIncludingClosed is the dashboard's list: closed links stay in
// it, marked Deleted, until the recovery period ends.
func (s *Service) ListArtifactsIncludingClosed(ctx context.Context, p *auth.Principal, limit, offset int) ([]ArtifactInfo, error) {
	return s.listArtifacts(ctx, p, limit, offset, true)
}

func (s *Service) ListArtifacts(ctx context.Context, p *auth.Principal, limit, offset int) ([]ArtifactInfo, error) {
	return s.listArtifacts(ctx, p, limit, offset, false)
}

func (s *Service) listArtifacts(ctx context.Context, p *auth.Principal, limit, offset int, includeClosed bool) ([]ArtifactInfo, error) {
	limit, offset = clampPage(limit, offset)
	var out []ArtifactInfo
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		rows, err := q.ListArtifacts(ctx, p.UserID, limit, offset, includeClosed)
		if err != nil {
			return err
		}
		for i := range rows {
			info, err := s.view(ctx, q, &rows[i])
			if err != nil {
				return err
			}
			out = append(out, info)
		}
		return nil
	})
	return out, err
}

func clampPage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// GetBuild returns a build of an artifact the principal owns.
func (s *Service) GetBuild(ctx context.Context, p *auth.Principal, buildID string) (BuildInfo, error) {
	var info BuildInfo
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		a, b, err := buildOf(ctx, q, buildID)
		if err != nil {
			return err
		}
		if _, err = owned(ctx, q, p, a.ID); err != nil {
			return err
		}
		info = buildView(b, a)
		return nil
	})
	return info, err
}

func buildOf(ctx context.Context, q *store.Q, buildID string) (*domain.Artifact, *domain.Build, error) {
	b, err := q.GetBuildMeta(ctx, buildID)
	if err != nil {
		if domain.IsKind(err, domain.KindNotFound) {
			return nil, nil, domain.NotFound("build")
		}
		return nil, nil, err
	}
	a, err := q.GetArtifact(ctx, b.ArtifactID)
	if err != nil {
		return nil, nil, domain.NotFound("build")
	}
	return a, b, nil
}

// BuildStatus reports a build without an owner check, for callers that already authorized it.
func (s *Service) BuildStatus(ctx context.Context, buildID string) (BuildInfo, error) {
	var info BuildInfo
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		a, b, err := buildOf(ctx, q, buildID)
		if err != nil {
			return err
		}
		info = buildView(b, a)
		return nil
	})
	return info, err
}

// Wait polls a build until it finishes or the timeout passes.
func (s *Service) Wait(ctx context.Context, buildID string, timeout time.Duration) (BuildInfo, error) {
	deadline := time.Now().Add(timeout)
	for {
		info, err := s.BuildStatus(ctx, buildID)
		if err != nil {
			return BuildInfo{}, err
		}
		if info.Status.Terminal() || !time.Now().Before(deadline) {
			return info, nil
		}
		select {
		case <-ctx.Done():
			return info, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Revisions lists the builds of an artifact, newest first.
func (s *Service) Revisions(ctx context.Context, p *auth.Principal, artifactID string) ([]BuildInfo, error) {
	return s.revisions(ctx, p, artifactID, false)
}

// RevisionsIncludingClosed is the dashboard's view: a closed link keeps its
// history while it can still be restored.
func (s *Service) RevisionsIncludingClosed(ctx context.Context, p *auth.Principal, artifactID string) ([]BuildInfo, error) {
	return s.revisions(ctx, p, artifactID, true)
}

func (s *Service) revisions(ctx context.Context, p *auth.Principal, artifactID string, includeClosed bool) ([]BuildInfo, error) {
	var out []BuildInfo
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		a, err := owned(ctx, q, p, artifactID)
		if includeClosed {
			a, err = ownedIncludingClosed(ctx, q, p, artifactID)
		}
		if err != nil {
			return err
		}
		builds, err := q.ListBuildsByArtifact(ctx, a.ID, 100)
		if err != nil {
			return err
		}
		for i := range builds {
			out = append(out, buildView(&builds[i], a))
		}
		return nil
	})
	return out, err
}

func (s *Service) mutate(ctx context.Context, p *auth.Principal, artifactID string, baseVersion int64, fn func(ctx context.Context, q *store.Q, a *domain.Artifact) (*domain.Artifact, error), closed func() error, audit domain.AuditAction, detail string) (ArtifactInfo, error) {
	var info ArtifactInfo
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		// A closed link is still the owner's artifact: it is what Restore
		// reopens. Every other mutation refuses it below.
		a, err := ownedIncludingClosed(ctx, q, p, artifactID)
		if err != nil {
			return err
		}
		if a.DeletedAt != nil && closed != nil {
			return closed()
		}
		if baseVersion <= 0 {
			return domain.E(domain.KindPrecondition, "base_version is required: call get_artifact for the current version")
		}
		if a.Version != baseVersion {
			return versionConflict(a.Version)
		}
		updated, err := fn(ctx, q, a)
		if err != nil {
			return err
		}
		// The entry joins the action's transaction: an action that rolls back
		// leaves no trace, and a logged action did happen.
		if err := q.InsertAudit(ctx, &domain.AuditEntry{ID: domain.NewID(), AccountID: p.UserID, ConnectionID: p.ConnectionID, Via: p.Via,
			Action: audit, TargetID: a.ID, Detail: detail, At: s.now()}); err != nil {
			return err
		}
		info, err = s.view(ctx, q, updated)
		return err
	})
	return info, err
}

// Delete closes the public link at once; files are purged by retention later.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, artifactID string, baseVersion int64) (ArtifactInfo, error) {
	return s.mutate(ctx, p, artifactID, baseVersion, func(ctx context.Context, q *store.Q, a *domain.Artifact) (*domain.Artifact, error) {
		now := s.now()
		if err := q.SetArtifactDeleted(ctx, a.ID, a.Version, now); err != nil {
			return nil, stale(ctx, q, p, a.ID)
		}
		a.DeletedAt, a.Version, a.UpdatedAt = &now, a.Version+1, now
		return a, nil
	}, func() error { return domain.Badf("the public link is already closed") }, domain.AuditClose, "")
}

// Restore reopens a link closed within the recovery window.
func (s *Service) Restore(ctx context.Context, p *auth.Principal, artifactID string, baseVersion int64, retain time.Duration) (ArtifactInfo, error) {
	return s.mutate(ctx, p, artifactID, baseVersion, func(ctx context.Context, q *store.Q, a *domain.Artifact) (*domain.Artifact, error) {
		now := s.now()
		if a.DeletedAt == nil || now.Sub(*a.DeletedAt) > retain {
			return nil, domain.Badf("artifact is not within the %d-day recovery period", int(retain/(24*time.Hour)))
		}
		if err := q.RestoreArtifact(ctx, a.ID, a.Version, now); err != nil {
			return nil, stale(ctx, q, p, a.ID)
		}
		a.DeletedAt, a.Version, a.UpdatedAt = nil, a.Version+1, now
		return a, nil
	}, nil, domain.AuditRestore, "")
}

// Rollback points the public link at an earlier successful revision.
func (s *Service) Rollback(ctx context.Context, p *auth.Principal, artifactID, buildID string, baseVersion int64) (ArtifactInfo, error) {
	return s.mutate(ctx, p, artifactID, baseVersion, func(ctx context.Context, q *store.Q, a *domain.Artifact) (*domain.Artifact, error) {
		b, err := q.GetBuildMeta(ctx, buildID)
		if err != nil {
			return nil, domain.Badf("revision is not available for rollback")
		}
		if b.Status == domain.BuildPruned {
			return nil, domain.Badf("revision was removed by retention: only the %d most recent revisions keep their content", s.d.Limits.MaxVersionsPerArtifact)
		}
		if b.ArtifactID != a.ID || b.Status != domain.BuildSucceeded || b.HTMLSize == 0 {
			return nil, domain.Badf("revision is not available for rollback")
		}
		now := s.now()
		if err := q.PublishRevision(ctx, a.ID, b.ID, a.Version, b.HTMLSize, now); err != nil {
			return nil, stale(ctx, q, p, a.ID)
		}
		a.PublishedBuildID, a.DesiredBuildID, a.PublishedByteSize = &b.ID, &b.ID, b.HTMLSize
		a.Version, a.UpdatedAt = a.Version+1, now
		return a, nil
	}, func() error { return domain.Badf("the public link is closed: restore it first") }, domain.AuditRollback, buildID)
}

// Read serves the public page. The link itself is the capability. It also
// returns the artifact's title and format: the reader names the page after
// the artifact, and whether it may add a visible heading depends on the
// document having been rendered.
func (s *Service) Read(ctx context.Context, artifactID string) (html []byte, etag, title string, format domain.Format, err error) {
	err = s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		a, err := q.GetArtifact(ctx, artifactID)
		if err != nil {
			return domain.NotFound("artifact")
		}
		if !a.CanRead("") {
			return domain.NotFound("artifact")
		}
		b, err := q.GetBuild(ctx, *a.PublishedBuildID)
		if err != nil {
			return domain.NotFound("artifact")
		}
		if html, err = s.d.Bodies.Get(ctx, b.HTMLKey, b.HTMLInline); err != nil {
			return err
		}
		etag = `"` + b.ID + `"`
		title, format = a.Title, a.Format
		return nil
	})
	return html, etag, title, format, err
}

// ---- transfer endpoints ----

// Capability derives the token that authorizes one build's transfers.
func (s *Service) Capability(buildID string) string {
	mac := hmac.New(sha256.New, []byte(s.d.TransferSecret))
	mac.Write([]byte("build:" + buildID))
	return hex.EncodeToString(mac.Sum(nil))
}

// transferCheck is what a transfer starts with: the running build it is for.
type transferCheck func(ctx context.Context, q *store.Q, buildID, token string) (*domain.Build, error)

// checkCapability is the check for callers that come from outside: they must
// hold the token of exactly this build. With no secret configured no token
// authorizes anything, so one minted over an empty key is refused here.
func (s *Service) checkCapability(ctx context.Context, q *store.Q, buildID, token string) (*domain.Build, error) {
	if s.d.TransferSecret == "" || token == "" || !hmac.Equal([]byte(token), []byte(s.Capability(buildID))) {
		return nil, domain.E(domain.KindUnauthorized, "invalid build capability")
	}
	return s.liveBuild(ctx, q, buildID)
}

// claimedBuild is the check for transfers that never leave this process. The
// worker has already claimed the build through the queue, so the token adds
// nothing and only liveness is left to verify.
func (s *Service) claimedBuild(ctx context.Context, q *store.Q, buildID, _ string) (*domain.Build, error) {
	return s.liveBuild(ctx, q, buildID)
}

// liveBuild returns the build a transfer is for while it may still run.
func (s *Service) liveBuild(ctx context.Context, q *store.Q, buildID string) (*domain.Build, error) {
	b, err := q.GetBuildMeta(ctx, buildID)
	if err != nil {
		return nil, domain.E(domain.KindGone, "build capability expired")
	}
	now := s.now()
	if b.Status != domain.BuildRunning || b.StartedAt == nil || now.Sub(*b.StartedAt) > s.d.TotalDeadline {
		return nil, domain.E(domain.KindGone, "build capability expired")
	}
	a, err := q.GetArtifact(ctx, b.ArtifactID)
	if err != nil || a.DeletedAt != nil {
		return nil, domain.E(domain.KindGone, "artifact was deleted")
	}
	return b, nil
}

// GetArtifactIncludingClosed is the dashboard's read: a closed link comes
// back marked Deleted and without content, so it can be shown and restored.
func (s *Service) GetArtifactIncludingClosed(ctx context.Context, p *auth.Principal, id string) (ArtifactInfo, error) {
	var info ArtifactInfo
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		a, err := ownedIncludingClosed(ctx, q, p, id)
		if err != nil {
			return err
		}
		info, err = s.view(ctx, q, a)
		return err
	})
	return info, err
}

// FetchSource hands the normalized package to a running build's renderer.
func (s *Service) FetchSource(ctx context.Context, buildID, capability string) ([]byte, error) {
	return s.fetchSource(ctx, buildID, capability, s.checkCapability)
}

func (s *Service) fetchSource(ctx context.Context, buildID, capability string, check transferCheck) ([]byte, error) {
	var source []byte
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		meta, err := check(ctx, q, buildID, capability)
		if err != nil {
			return err
		}
		b, err := q.GetBuild(ctx, meta.ID)
		if err != nil {
			return err
		}
		source, err = s.d.Bodies.Get(ctx, b.SourceKey, b.SourceInline)
		return err
	})
	return source, err
}

// PutResult accepts a rendered page for a running build and publishes it
// when the artifact still wants this build. The page is written before the
// transaction: only the transaction changes what readers see.
func (s *Service) PutResult(ctx context.Context, buildID, capability string, page []byte) (BuildInfo, error) {
	return s.putResult(ctx, buildID, capability, s.checkCapability, page)
}

func (s *Service) putResult(ctx context.Context, buildID, capability string, check transferCheck, page []byte) (BuildInfo, error) {
	if len(page) == 0 || int64(len(page)) > s.d.Limits.MaxHTMLBytes || !bytes.Contains(bytes.ToLower(page[:min(len(page), 4096)]), []byte("<html")) {
		return BuildInfo{}, domain.Badf("invalid HTML result")
	}
	page, err := render.Standalone(page)
	if err != nil {
		var inv *render.InvalidSource
		if errors.As(err, &inv) {
			return BuildInfo{}, domain.Badf("%s", inv.Reason)
		}
		return BuildInfo{}, err
	}
	key, inline, err := s.d.Bodies.Put(ctx, s.resultKey(buildID), page)
	if err != nil {
		return BuildInfo{}, err
	}
	discard := func() { _ = s.d.Bodies.Delete(ctx, key) }
	var info BuildInfo
	var cleared []domain.Build
	var took time.Duration
	now := s.now()
	err = s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		meta, err := check(ctx, q, buildID, capability)
		if err != nil {
			discard()
			return err
		}
		if meta.StartedAt != nil {
			took = now.Sub(*meta.StartedAt)
		}
		a, err := q.GetArtifact(ctx, meta.ArtifactID)
		if err != nil {
			discard()
			return err
		}
		if ok, err := q.AddUserBytes(ctx, a.OwnerID, int64(len(page)), s.d.Limits.MaxBytesPerUser); err != nil {
			discard()
			return err
		} else if !ok {
			_ = q.SetBuildState(ctx, meta.ID, domain.BuildRunning, domain.BuildFailed, nil, &now, "quota_exceeded: storage limit exceeded")
			discard()
			return quota("storage limit exceeded")
		}
		b := *meta
		b.HTMLKey, b.HTMLInline, b.HTMLSize = key, inline, int64(len(page))
		if err := q.AttachResult(ctx, meta.ID, key, inline, int64(len(page)), now); err != nil {
			discard()
			return domain.E(domain.KindGone, "build is no longer running")
		}
		if _, err := q.PublishIfDesired(ctx, meta.ID, int64(len(page)), now); err != nil {
			return err
		}
		b.Status, b.FinishedAt = domain.BuildSucceeded, &now
		if a, err = q.GetArtifact(ctx, a.ID); err != nil {
			return err
		}
		if cleared, err = s.pruneRevisions(ctx, q, a); err != nil {
			return err
		}
		info = buildView(&b, a)
		return nil
	})
	if err != nil {
		return BuildInfo{}, err
	}
	s.dropBodies(ctx, cleared)
	// The render is over and the page is public: report both.
	s.d.observer().RenderDone(OutcomeSucceeded, took)
	s.d.observer().Published(int64(len(page)))
	return info, nil
}

// PutError records a renderer failure.
func (s *Service) PutError(ctx context.Context, buildID, capability, message string) error {
	return s.putError(ctx, buildID, capability, s.checkCapability, message)
}

func (s *Service) putError(ctx context.Context, buildID, capability string, check transferCheck, message string) error {
	now := s.now()
	var took time.Duration
	err := s.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		meta, err := check(ctx, q, buildID, capability)
		if err != nil {
			return err
		}
		if err := q.SetBuildState(ctx, meta.ID, domain.BuildRunning, domain.BuildFailed, nil, &now, clip(message, 16000)); err != nil {
			return err
		}
		if meta.StartedAt != nil {
			took = now.Sub(*meta.StartedAt)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Reported once the row has moved: a build the worker already failed is
	// refused by the compare-and-set above and is not counted twice.
	s.d.observer().RenderDone(OutcomeFailed, took)
	return nil
}

// InProcessTransfer performs a build's transfers without leaving the worker,
// for the local executor. It runs the code the HTTP endpoints run, minus the
// token check: nothing crosses a trust boundary, so this deployment needs no
// transfer secret.
func (s *Service) InProcessTransfer() build.Transfer { return inProcess{s} }

type inProcess struct{ s *Service }

func (t inProcess) FetchSource(ctx context.Context, buildID, capability string) ([]byte, error) {
	return t.s.fetchSource(ctx, buildID, capability, t.s.claimedBuild)
}

func (t inProcess) PutResult(ctx context.Context, buildID, capability string, html []byte) error {
	_, err := t.s.putResult(ctx, buildID, capability, t.s.claimedBuild, html)
	return err
}

func (t inProcess) PutError(ctx context.Context, buildID, capability, msg string) error {
	return t.s.putError(ctx, buildID, capability, t.s.claimedBuild, msg)
}

// Ready reports whether the metadata store answers.
func (s *Service) Ready(ctx context.Context) error { return s.d.Store.Ping(ctx) }

// BodyLimit rejects bodies larger than n bytes before any handler reads them.
func (s *Service) BodyLimit(n int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, n)
		next.ServeHTTP(w, r)
	})
}
