package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

// publishHTML creates or updates a raw page through the HTTP API. Raw pages
// are published at once, so no render is needed to grow the revision history.
// It returns the artifact id, the build id and the resulting version.
func (h *harness) publishHTML(t *testing.T, artifactID string, version int64, marker string) (string, string, int64) {
	t.Helper()
	body := map[string]any{"format": "html", "idempotency_key": "rev-" + marker,
		"content": "<!DOCTYPE html><html><head><title>t</title></head><body><p>" + marker + "</p>" + strings.Repeat("x", 96) + "</body></html>"}
	method, p := http.MethodPost, "/api/v1/artifacts"
	if artifactID != "" {
		method, p = http.MethodPut, "/api/v1/artifacts/"+artifactID
	}
	headers := map[string]string{}
	if version > 0 {
		headers["If-Match"] = strconv.FormatInt(version, 10)
	}
	status, _, out := h.do(method, p, h.token, body, headers)
	if status != http.StatusCreated {
		t.Fatalf("publish %s: %d %s", marker, status, out)
	}
	var resp struct {
		Artifact artifacts.ArtifactInfo `json:"artifact"`
		Build    artifacts.BuildInfo    `json:"build"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Artifact.ArtifactID, resp.Build.BuildID, resp.Artifact.Version
}

func (h *harness) revisions(t *testing.T, artifactID string) []artifacts.BuildInfo {
	t.Helper()
	status, _, out := h.do("GET", "/api/v1/artifacts/"+artifactID+"/revisions", h.token, nil, nil)
	var resp struct {
		Revisions []artifacts.BuildInfo `json:"revisions"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || status != http.StatusOK {
		t.Fatalf("revisions: %d %v %s", status, err, out)
	}
	return resp.Revisions
}

func (h *harness) storedBuild(t *testing.T, id string) *domain.Build {
	t.Helper()
	var b *domain.Build
	if err := h.app.Store.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		var err error
		if b, err = q.GetBuild(ctx, id); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return b
}

func (h *harness) rollback(t *testing.T, artifactID, buildID string, version int64) (int, string) {
	t.Helper()
	status, _, out := h.do("POST", "/api/v1/artifacts/"+artifactID+"/rollback", h.token, map[string]string{"build_id": buildID},
		map[string]string{"If-Match": strconv.FormatInt(version, 10)})
	return status, out
}

// The revision limit keeps the newest N revisions and the published one.
func TestRevisionLimit(t *testing.T) {
	// Bodies larger than the inline threshold land in the blob store, where
	// their removal is observable.
	h := newHarnessWith(t, func(c *config.Config) { c.Blob.InlineMax = 32 })
	h.t = t
	ctx := context.Background()

	artifactID, first, version := h.publishHTML(t, "", 0, "v1")
	builds := []string{first}
	for i := 2; i <= 12; i++ {
		_, id, v := h.publishHTML(t, artifactID, version, fmt.Sprintf("v%d", i))
		builds, version = append(builds, id), v
	}
	revs := h.revisions(t, artifactID)
	if len(revs) != 10 {
		t.Fatalf("ten revisions must remain, got %d", len(revs))
	}
	for _, id := range builds[:2] {
		if b := h.storedBuild(t, id); b.Status != domain.BuildPruned || b.SourceSize != 0 || b.HTMLSize != 0 || b.SourceInline != nil {
			t.Fatalf("pruned revision %s: %+v", id, b)
		}
	}
	results, _ := h.app.blobs.List(ctx, "results/")
	sources, _ := h.app.blobs.List(ctx, "documents/")
	if len(results) != 10 || len(sources) != 0 {
		t.Fatalf("blobs after pruning: results=%d sources=%d", len(results), len(sources))
	}
	// The quota follows the content: one body per revision for html artifacts.
	var used int64
	var kept int64
	for _, r := range revs {
		kept += h.storedBuild(t, r.BuildID).SourceSize
	}
	if err := h.app.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		u, err := q.GetUser(ctx, h.user.ID)
		used = u.BytesUsed
		return err
	}); err != nil || used != kept {
		t.Fatalf("quota after pruning: used=%d kept=%d err=%v", used, kept, err)
	}
	// A pruned revision cannot be restored, and the refusal says why.
	if status, out := h.rollback(t, artifactID, builds[0], version); status != http.StatusUnprocessableEntity || !strings.Contains(out, "retention") {
		t.Fatalf("rollback to a pruned revision: %d %s", status, out)
	}

	// Rolling back publishes an older revision, but only until a newer one
	// lands; after that the old revision ages out like any other.
	if status, out := h.rollback(t, artifactID, builds[2], version); status != http.StatusOK {
		t.Fatalf("rollback to a retained revision: %d %s", status, out)
	}
	version++
	for i := 13; i <= 21; i++ {
		_, _, version = h.publishHTML(t, artifactID, version, fmt.Sprintf("v%d", i))
	}
	if revs = h.revisions(t, artifactID); len(revs) != 10 {
		t.Fatalf("ten newest revisions must remain, got %d", len(revs))
	}
	if b := h.storedBuild(t, builds[2]); b.Status != domain.BuildPruned {
		t.Fatalf("an unpublished revision must age out: %+v", b)
	}
	if status, _, body := h.do("GET", "/d/"+artifactID+"/", "", nil, nil); status != http.StatusOK || !strings.Contains(body, "v21") {
		t.Fatalf("reader must serve the newest revision: %d", status)
	}
}

// Zero disables the limit.
func TestRevisionLimitDisabled(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) { c.Blob.InlineMax = 32; c.Limits.MaxVersionsPerArtifact = 0 })
	h.t = t
	artifactID, _, version := h.publishHTML(t, "", 0, "v1")
	for i := 2; i <= 4; i++ {
		artifactID, _, version = h.publishHTML(t, artifactID, version, fmt.Sprintf("v%d", i))
	}
	if revs := h.revisions(t, artifactID); len(revs) != 4 {
		t.Fatalf("every revision must remain, got %d", len(revs))
	}
}

// Rendered documents take the same path: the limit applies when a build lands.
func TestRevisionLimitRendered(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) { c.Limits.MaxVersionsPerArtifact = 2 })
	h.t = t
	res, rpcErr := h.tool("publish_artifact", map[string]any{"format": "markdown", "idempotency_key": "r1", "content": "# one\n", "wait_seconds": 0})
	if rpcErr != nil || res.IsError {
		t.Fatalf("publish: %v %s", rpcErr, h.text(res))
	}
	first := h.decode(res)
	h.settle(first.Build.BuildID)
	version := first.Artifact.Version
	var second string
	for i := 2; i <= 3; i++ {
		res, rpcErr = h.tool("update_artifact", map[string]any{"artifact_id": first.Artifact.ArtifactID, "base_version": version, "idempotency_key": fmt.Sprintf("r%d", i),
			"content": fmt.Sprintf("# revision %d\n", i), "wait_seconds": 0})
		if rpcErr != nil || res.IsError {
			t.Fatalf("update %d: %v %s", i, rpcErr, h.text(res))
		}
		upd := h.decode(res)
		if i == 2 {
			second = upd.Build.BuildID
		}
		if done := h.settle(upd.Build.BuildID); done.Status != domain.BuildSucceeded {
			t.Fatalf("update %d build: %+v", i, done)
		}
		version = upd.Artifact.Version
	}
	if revs := h.revisions(t, first.Artifact.ArtifactID); len(revs) != 2 {
		t.Fatalf("two rendered revisions must remain, got %d", len(revs))
	}
	if b := h.storedBuild(t, first.Build.BuildID); b.Status != domain.BuildPruned {
		t.Fatalf("oldest rendered revision must be pruned: %+v", b)
	}
	if b := h.storedBuild(t, second); b.Status != domain.BuildSucceeded || b.SourceSize == 0 {
		t.Fatalf("retained rendered revision must keep its source: %+v", b)
	}
}
