package store

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

var now = time.Now().UTC().Truncate(time.Microsecond)

func openTest(t *testing.T) (Store, *Bodies) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(ctx, MetaConfig{Driver: "sqlite", SQLitePath: filepath.Join(dir, "meta.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate must be idempotent: %v", err)
	}
	blobs, err := NewDiskBlobs(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, &Bodies{Blobs: blobs, InlineMax: 16}
}

// tx runs fn in a transaction and fails the test on error.
func tx(t *testing.T, st Store, fn func(ctx context.Context, q *Q) error) {
	t.Helper()
	if err := st.InTx(context.Background(), fn); err != nil {
		t.Fatalf("InTx: %v", err)
	}
}

func seedUser(q *Q, ctx context.Context, id string) error {
	_, err := q.UpsertUser(ctx, &domain.User{ID: id, Email: id + "@example.com", CreatedAt: now})
	return err
}

func TestUsersAndQuota(t *testing.T) {
	st, _ := openTest(t)
	tx(t, st, func(ctx context.Context, q *Q) error {
		u := &domain.User{ID: domain.NewID(), Email: domain.NormalizeEmail(" A@Example.com "), Roles: []domain.Role{"editor"}, CreatedAt: now}
		id1, err := q.UpsertUser(ctx, u)
		if err != nil {
			return err
		}
		u.ID, u.DisplayName = domain.NewID(), "Alice"
		id2, err := q.UpsertUser(ctx, u)
		if err != nil || id1 != id2 {
			t.Fatalf("upsert must reuse the email: %v %q %q", err, id1, id2)
		}
		if ok, err := q.AddUserBytes(ctx, id1, 60, 100); err != nil || !ok {
			t.Fatalf("first charge: %v %v", ok, err)
		}
		if ok, err := q.AddUserBytes(ctx, id1, 60, 100); err != nil || ok {
			t.Fatalf("over-limit charge must be refused: %v %v", ok, err)
		}
		if ok, err := q.AddUserBytes(ctx, id1, -50, 100); err != nil || !ok {
			t.Fatalf("refund: %v %v", ok, err)
		}
		got, err := q.UserByEmail(ctx, "a@example.com")
		if err != nil || got.BytesUsed != 10 || got.DisplayName != "Alice" || len(got.Roles) != 1 {
			t.Fatalf("user roundtrip: %v %+v", err, got)
		}
		if _, err := q.GetUser(ctx, "missing"); !domain.IsKind(err, domain.KindNotFound) {
			t.Fatalf("missing user must be not_found: %v", err)
		}
		return nil
	})
}

func TestConnectionLifecycle(t *testing.T) {
	st, _ := openTest(t)
	hash := "h1"
	exp := now.Add(time.Hour)
	tx(t, st, func(ctx context.Context, q *Q) error {
		if err := seedUser(q, ctx, "u"); err != nil {
			return err
		}
		return q.InsertConnection(ctx, &domain.Connection{ID: "c1", UserID: "u", Kind: domain.ConnectionPAT, Label: "codex", TokenHash: &hash, ExpiresAt: &exp, CreatedAt: now})
	})
	tx(t, st, func(ctx context.Context, q *Q) error {
		c, err := q.ConnectionByTokenHash(ctx, hash, now)
		if err != nil || c.ID != "c1" || !c.ActiveAt(now) {
			t.Fatalf("active token: %v %+v", err, c)
		}
		if _, err := q.ConnectionByTokenHash(ctx, hash, exp); !domain.IsKind(err, domain.KindNotFound) {
			t.Fatalf("expired token must be not_found: %v", err)
		}
		if err := q.RevokeConnection(ctx, "c1", now); err != nil {
			return err
		}
		if _, err := q.ConnectionByTokenHash(ctx, hash, now); err == nil {
			t.Fatal("revoked token must not resolve")
		}
		if list, err := q.ListConnections(ctx, "u"); err != nil || len(list) != 0 {
			t.Fatalf("revoked connections must not be listed: %v %v", err, list)
		}
		return nil
	})
}

func TestBuildLifecycle(t *testing.T) {
	st, bodies := openTest(t)
	ctx := context.Background()
	var artifactID, buildID, staleID string
	tx(t, st, func(ctx context.Context, q *Q) error {
		if err := seedUser(q, ctx, "u"); err != nil {
			return err
		}
		artifactID, buildID = domain.NewID(), domain.NewID()
		err := q.InsertArtifact(ctx, &domain.Artifact{ID: artifactID, OwnerID: "u", ConnectionID: "c", Format: domain.FormatMarkdown,
			Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now, DesiredBuildID: &buildID})
		if err != nil {
			return err
		}
		return q.InsertBuild(ctx, &domain.Build{ID: buildID, ArtifactID: artifactID, Status: domain.BuildStaging, SHA256: "s", Idempotency: "i1", RequestHash: "r", CreatedAt: now})
	})

	// The source exceeds the test inline limit, so it lands in the blob store.
	source := []byte("this source is definitely longer than sixteen bytes")
	key := "documents/" + artifactID + "/" + buildID + "/source.qmd"
	keyOut, inline, err := bodies.Put(ctx, key, source)
	if err != nil || keyOut != key || inline != nil {
		t.Fatalf("Put: %v %q %v", err, keyOut, inline)
	}
	if _, _, err := bodies.Put(ctx, key, source); err != nil {
		t.Fatalf("second Put must be idempotent: %v", err)
	}
	if _, _, err := bodies.Put(ctx, "", []byte("tiny")); err != nil {
		t.Fatalf("inline Put: %v", err)
	}

	tx(t, st, func(ctx context.Context, q *Q) error {
		if err := q.AttachSource(ctx, buildID, keyOut, inline, int64(len(source))); err != nil {
			return err
		}
		if err := q.AttachSource(ctx, buildID, keyOut, inline, int64(len(source))); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("AttachSource must be staging->queued only: %v", err)
		}
		if err := q.SetBuildState(ctx, buildID, domain.BuildQueued, domain.BuildRunning, &now, nil, ""); err != nil {
			return err
		}

		// A superseded build stores its result but never flips the pointer.
		staleID = domain.NewID()
		if err := q.InsertBuild(ctx, &domain.Build{ID: staleID, ArtifactID: artifactID, Status: domain.BuildRunning, SHA256: "s", Idempotency: "i2", RequestHash: "r", CreatedAt: now, StartedAt: &now}); err != nil {
			return err
		}
		if err := q.AttachResult(ctx, staleID, "", []byte("<html></html>"), 13, now); err != nil {
			return err
		}
		if ok, err := q.PublishIfDesired(ctx, staleID, 13, now); err != nil || ok {
			t.Fatalf("stale build must not publish: %v %v", ok, err)
		}

		html := []byte("<html>ok</html>")
		if err := q.AttachResult(ctx, buildID, "", html, int64(len(html)), now); err != nil {
			return err
		}
		if ok, err := q.PublishIfDesired(ctx, buildID, int64(len(html)), now); err != nil || !ok {
			t.Fatalf("desired build must publish: %v %v", ok, err)
		}
		a, err := q.GetArtifact(ctx, artifactID)
		if err != nil || a.PublishedBuildID == nil || *a.PublishedBuildID != buildID || a.FirstPublishedAt == nil || !a.CanRead("") {
			t.Fatalf("artifact after publish: %v %+v", err, a)
		}
		if n, _ := q.CountBuildsByStatus(ctx, domain.BuildSucceeded); n != 2 {
			t.Fatalf("succeeded count: %d", n)
		}
		listed, _ := q.ListBuildsByStatus(ctx, domain.BuildSucceeded, 10)
		if len(listed) != 2 {
			t.Fatalf("list by status: %+v", listed)
		}
		for _, lb := range listed {
			want := int64(0)
			if lb.ID == buildID {
				want = int64(len(source))
			}
			if lb.SourceSize != want || lb.SourceInline != nil {
				t.Fatalf("listed build %s: size %d want %d", lb.ID, lb.SourceSize, want)
			}
		}

		// Optimistic concurrency: the caller must present the current version.
		next := domain.NewID()
		if err := q.ReviseArtifact(ctx, artifactID, 99, next, nil, now); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("stale version must be refused: %v", err)
		}
		title := "New title"
		if err := q.ReviseArtifact(ctx, artifactID, 1, next, &title, now); err != nil {
			t.Fatalf("revise: %v", err)
		}
		if a, _ = q.GetArtifact(ctx, artifactID); a.Version != 2 || a.Title != "New title" || *a.DesiredBuildID != next || *a.PublishedBuildID != buildID {
			t.Fatalf("artifact after revise: %+v", a)
		}
		if err := q.SetArtifactDeleted(ctx, artifactID, 2, now); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if a, _ = q.GetArtifact(ctx, artifactID); a.DeletedAt == nil || a.CanRead("") {
			t.Fatalf("deleted artifact must not be readable: %+v", a)
		}
		if err := q.RestoreArtifact(ctx, artifactID, 3, now); err != nil {
			t.Fatalf("restore: %v", err)
		}

		full, err := q.GetBuild(ctx, buildID)
		if err != nil || string(full.HTMLInline) != "<html>ok</html>" || full.SourceKey != key || full.FinishedAt == nil {
			t.Fatalf("full build: %v %+v", err, full)
		}
		body, err := bodies.Get(ctx, full.SourceKey, full.SourceInline)
		if err != nil || string(body) != string(source) {
			t.Fatalf("source roundtrip: %v %q", err, body)
		}
		if byIDem, err := q.BuildByIdempotency(ctx, "i1"); err != nil || byIDem.ID != buildID {
			t.Fatalf("idempotency lookup: %v", err)
		}
		if err := q.Heartbeat(ctx, "worker", now); err != nil {
			return err
		}
		if got, err := q.HeartbeatOf(ctx, "worker"); err != nil || got == nil || !got.Equal(now) {
			t.Fatalf("heartbeat: %v %v", err, got)
		}
		return nil
	})

	list, err := bodies.Blobs.List(ctx, "documents/")
	if err != nil || len(list) != 1 || list[0].Key != key || list[0].Size != int64(len(source)) {
		t.Fatalf("list: %v %+v", err, list)
	}
	if err := bodies.Blobs.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := bodies.Blobs.Get(ctx, key); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("deleted blob: %v", err)
	}
	if _, err := bodies.Blobs.Put(ctx, "../escape", strings.NewReader("x")); err == nil {
		t.Fatal("traversal key must be rejected")
	}
	if _, err := bodies.Blobs.Put(ctx, "dir/", strings.NewReader("x")); err == nil {
		t.Fatal("directory-like key must be rejected")
	}
}

func TestDialectRebind(t *testing.T) {
	if got := rebind("postgres", "UPDATE t SET a = ?, b = ? WHERE id = ?"); got != "UPDATE t SET a = $1, b = $2 WHERE id = $3" {
		t.Fatal(got)
	}
	if got := rebind("sqlite", "a = ?"); got != "a = ?" {
		t.Fatal(got)
	}
}

func TestClearBuildBodies(t *testing.T) {
	st, _ := openTest(t)
	ctx := context.Background()
	var artifactID string
	tx(t, st, func(ctx context.Context, q *Q) error {
		if err := seedUser(q, ctx, "u"); err != nil {
			return err
		}
		artifactID = domain.NewID()
		return q.InsertArtifact(ctx, &domain.Artifact{ID: artifactID, OwnerID: "u", ConnectionID: "c", Format: domain.FormatHTML, Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now})
	})
	mk := func(i int, status domain.BuildStatus) {
		tx(t, st, func(ctx context.Context, q *Q) error {
			return q.InsertBuild(ctx, &domain.Build{ID: "b" + strconv.Itoa(i), ArtifactID: artifactID, Status: status, SHA256: "s", Idempotency: "i" + strconv.Itoa(i),
				RequestHash: "r", CreatedAt: now.Add(time.Duration(i) * time.Second), SourceInline: []byte("source"), SourceSize: 6, HTMLInline: []byte("html"), HTMLSize: 4})
		})
	}
	mk(1, domain.BuildSucceeded)
	mk(2, domain.BuildFailed)
	mk(3, domain.BuildSucceeded)
	tx(t, st, func(ctx context.Context, q *Q) error {
		// Only successful revisions count, newest first.
		rows, err := q.ListSucceededBuilds(ctx, artifactID, 10)
		if err != nil || len(rows) != 2 || rows[0].ID != "b3" {
			t.Fatalf("succeeded builds: %v %+v", err, rows)
		}
		if err := q.ClearBuildBodies(ctx, "b1"); err != nil {
			return err
		}
		// A tombstone cannot be cleared twice, and a failed build is not a revision.
		if err := q.ClearBuildBodies(ctx, "b1"); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("second clear must not apply: %v", err)
		}
		if err := q.ClearBuildBodies(ctx, "b2"); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("failed builds are not pruned here: %v", err)
		}
		b, err := q.GetBuild(ctx, "b1")
		if err != nil || b.Status != domain.BuildPruned || b.SourceSize != 0 || b.HTMLSize != 0 || b.SourceInline != nil || b.HTMLInline != nil {
			t.Fatalf("tombstone: %v %+v", err, b)
		}
		if rows, err = q.ListSucceededBuilds(ctx, artifactID, 10); err != nil || len(rows) != 1 {
			t.Fatalf("pruned revisions must leave the list: %v %+v", err, rows)
		}
		return nil
	})
	_ = ctx
}

func TestUserPasswordLifecycle(t *testing.T) {
	st, _ := openTest(t)
	var id string
	tx(t, st, func(ctx context.Context, q *Q) error {
		var err error
		id, err = q.UpsertUser(ctx, &domain.User{ID: domain.NewID(), Email: "pw@example.com", CreatedAt: now})
		return err
	})
	tx(t, st, func(ctx context.Context, q *Q) error {
		if _, _, _, err := q.UserPassword(ctx, id); !domain.IsKind(err, domain.KindNotFound) {
			t.Fatalf("an account without a password must read as not found, got %v", err)
		}
		if err := q.SetUserPassword(ctx, id, "hash-1", now); err != nil {
			return err
		}
		if hash, failed, locked, err := q.UserPassword(ctx, id); err != nil || hash != "hash-1" || failed != 0 || !locked.IsZero() {
			t.Fatalf("after setting: %q %d %v %v", hash, failed, locked, err)
		}
		if locked, err := q.UserPasswordFailed(ctx, id, 2, time.Minute, now); err != nil || locked {
			t.Fatalf("the first failure must not lock: locked=%v err=%v", locked, err)
		}
		if locked, err := q.UserPasswordFailed(ctx, id, 2, time.Minute, now); err != nil || !locked {
			t.Fatalf("the second failure must lock: locked=%v err=%v", locked, err)
		}
		if _, failed, locked, err := q.UserPassword(ctx, id); err != nil || failed != 2 || !locked.Equal(now.Add(time.Minute)) {
			t.Fatalf("while locked: %d %v %v", failed, locked, err)
		}
		// A new password lifts the lock.
		if err := q.SetUserPassword(ctx, id, "hash-2", now); err != nil {
			return err
		}
		if hash, failed, locked, err := q.UserPassword(ctx, id); err != nil || hash != "hash-2" || failed != 0 || !locked.IsZero() {
			t.Fatalf("after replacing: %q %d %v %v", hash, failed, locked, err)
		}
		if _, err := q.UserPasswordFailed(ctx, id, 2, time.Minute, now); err != nil {
			return err
		}
		if err := q.UserPasswordSucceeded(ctx, id, now); err != nil {
			return err
		}
		if _, failed, locked, err := q.UserPassword(ctx, id); err != nil || failed != 0 || !locked.IsZero() {
			t.Fatalf("after a success: %d %v %v", failed, locked, err)
		}
		return nil
	})
}

func TestMaintenanceQueries(t *testing.T) {
	st, _ := openTest(t)
	ctx := context.Background()
	day := 24 * time.Hour
	// The maintenance clock sits 40 days after the shared "now": rows are
	// seeded relative to it so that "older than" is unambiguous.
	at := now.Add(40 * day)
	var open, old, young string
	tx(t, st, func(ctx context.Context, q *Q) error {
		if err := seedUser(q, ctx, "u"); err != nil {
			return err
		}
		open, old, young = domain.NewID(), domain.NewID(), domain.NewID()
		for _, a := range []*domain.Artifact{
			{ID: open, OwnerID: "u", ConnectionID: "c", Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now},
			{ID: old, OwnerID: "u", ConnectionID: "c", Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now, DeletedAt: ptrTime(at.Add(-31 * day))},
			{ID: young, OwnerID: "u", ConnectionID: "c", Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now, DeletedAt: ptrTime(at.Add(-2 * day))},
		} {
			if err := q.InsertArtifact(ctx, a); err != nil {
				return err
			}
		}
		fin := func(d time.Duration) *time.Time { v := at.Add(-d); return &v }
		builds := []*domain.Build{
			// Failed long ago, with an error and a body: a candidate.
			{ID: "f-old", ArtifactID: open, Status: domain.BuildFailed, Error: "boom", FinishedAt: fin(8 * day), CreatedAt: now, SourceInline: []byte("source"), SourceSize: 6, SHA256: "s", Idempotency: "i1", RequestHash: "r"},
			// Failed recently: keep.
			{ID: "f-new", ArtifactID: open, Status: domain.BuildFailed, Error: "boom", FinishedAt: fin(2 * day), CreatedAt: now, SourceInline: []byte("source"), SourceSize: 6, SHA256: "s", Idempotency: "i2", RequestHash: "r"},
			// Cancelled before it started: its age counts from the creation.
			{ID: "c-old", ArtifactID: open, Status: domain.BuildCancelled, CreatedAt: at.Add(-10 * day), SourceKey: "documents/x/source.qmd", SourceSize: 12, SHA256: "s", Idempotency: "i3", RequestHash: "r"},
			// A successful revision is not the maintenance pass's business.
			{ID: "ok", ArtifactID: open, Status: domain.BuildSucceeded, FinishedAt: fin(40 * day), CreatedAt: now, SourceInline: []byte("source"), SourceSize: 6, SHA256: "s", Idempotency: "i4", RequestHash: "r"},
			{ID: "d-build", ArtifactID: old, Status: domain.BuildSucceeded, CreatedAt: now, SourceKey: "documents/y/source.qmd", SourceSize: 7, SHA256: "s", Idempotency: "i5", RequestHash: "r"},
			{ID: "y-build", ArtifactID: young, Status: domain.BuildSucceeded, CreatedAt: now, SourceInline: []byte("source"), SourceSize: 6, SHA256: "s", Idempotency: "i6", RequestHash: "r"},
		}
		for _, b := range builds {
			if err := q.InsertBuild(ctx, b); err != nil {
				return err
			}
		}
		return nil
	})
	tx(t, st, func(ctx context.Context, q *Q) error {
		rows, err := q.ListFinishedBuildsBefore(ctx, at.Add(-7*day), 100)
		if err != nil || len(rows) != 2 {
			t.Fatalf("finished before: %v %+v", err, rows)
		}
		// Oldest first: the cancelled build never started, so its creation is its end.
		if rows[0].ID != "c-old" || rows[1].ID != "f-old" {
			t.Fatalf("order: %+v", rows)
		}
		if err := q.ClearBuildBodiesTo(ctx, "f-old", domain.BuildFailed, domain.BuildFailed); err != nil {
			return err
		}
		// Freed once: the second attempt is refused, so no quota is returned twice.
		if err := q.ClearBuildBodiesTo(ctx, "f-old", domain.BuildFailed, domain.BuildFailed); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("second clear must not apply: %v", err)
		}
		// The wrong "from" status is refused too.
		if err := q.ClearBuildBodiesTo(ctx, "f-new", domain.BuildSucceeded, domain.BuildPruned); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("a failed build is not a revision: %v", err)
		}
		b, err := q.GetBuild(ctx, "f-old")
		if err != nil || b.Status != domain.BuildFailed || b.Error != "" || b.SourceSize != 0 || b.SourceInline != nil {
			t.Fatalf("cleared failed build: %v %+v", err, b)
		}
		if rows, err = q.ListFinishedBuildsBefore(ctx, at.Add(-7*day), 100); err != nil || len(rows) != 1 || rows[0].ID != "c-old" {
			t.Fatalf("a cleared build is not a candidate again: %v %+v", err, rows)
		}
		// A closed link younger than the window is kept; an older one goes, builds included.
		if err := q.DeleteArtifact(ctx, young, at.Add(-30*day)); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("a young closed link must not be deleted: %v", err)
		}
		if err := q.DeleteArtifact(ctx, old, at.Add(-30*day)); err != nil {
			return err
		}
		if _, err := q.GetArtifact(ctx, old); !domain.IsKind(err, domain.KindNotFound) {
			t.Fatalf("the old closed artifact is still there: %v", err)
		}
		if rows, err := q.ListBuildsOf(ctx, old); err != nil || len(rows) != 0 {
			t.Fatalf("the builds of the deleted artifact survive: %v %+v", err, rows)
		}
		if err := q.DeleteArtifact(ctx, old, at.Add(-30*day)); !errors.Is(err, ErrNotApplied) {
			t.Fatalf("deleting twice must not apply: %v", err)
		}
		// One pass per period: the first claim wins, the next one waits for the period.
		if ok, err := q.ClaimMaintenance(ctx, at, time.Hour); err != nil || !ok {
			t.Fatalf("first claim: %v %v", ok, err)
		}
		if ok, err := q.ClaimMaintenance(ctx, at.Add(time.Hour-time.Second), time.Hour); err != nil || ok {
			t.Fatalf("claim inside the period: %v %v", ok, err)
		}
		if ok, err := q.ClaimMaintenance(ctx, at.Add(time.Hour), time.Hour); err != nil || !ok {
			t.Fatalf("claim at the end of the period: %v %v", ok, err)
		}
		return nil
	})
	_ = ctx
}

func TestAuditLog(t *testing.T) {
	st, _ := openTest(t)
	old := now.Add(-48 * time.Hour)
	tx(t, st, func(ctx context.Context, q *Q) error {
		return q.InsertAudit(ctx, &domain.AuditEntry{ID: "a1", AccountID: "u", ConnectionID: "c", Via: "pat", Action: domain.AuditClose, TargetID: "art", At: old})
	})
	tx(t, st, func(ctx context.Context, q *Q) error {
		for _, e := range []*domain.AuditEntry{
			{ID: "a2", AccountID: "u", Via: "session", Action: domain.AuditTokenCreate, TargetID: "c1", Detail: "codex", At: now},
			{ID: "a3", AccountID: "u", Via: "password", Action: domain.AuditLogin, At: now.Add(time.Second)},
			{ID: "a4", AccountID: "other", Action: domain.AuditLogin, At: now},
		} {
			if err := q.InsertAudit(ctx, e); err != nil {
				return err
			}
		}
		return nil
	})
	tx(t, st, func(ctx context.Context, q *Q) error {
		list, err := q.ListAudit(ctx, "u", "", 10, 0)
		if err != nil || len(list) != 3 || list[0].ID != "a3" || list[2].ID != "a1" || list[2].At != old || list[2].ConnectionID != "c" {
			t.Fatalf("all entries of the account, newest first: %v %+v", err, list)
		}
		if list, err = q.ListAudit(ctx, "u", domain.AuditTokenCreate, 10, 0); err != nil || len(list) != 1 || list[0].Detail != "codex" || list[0].Via != "session" {
			t.Fatalf("filter by action: %v %+v", err, list)
		}
		if list, err = q.ListAudit(ctx, "u", "", 2, 2); err != nil || len(list) != 1 || list[0].ID != "a1" {
			t.Fatalf("limit and offset: %v %+v", err, list)
		}
		if n, err := q.CountAudit(ctx, "u", ""); err != nil || n != 3 {
			t.Fatalf("count: %v %d", err, n)
		}
		if n, err := q.CountAudit(ctx, "u", domain.AuditClose); err != nil || n != 1 {
			t.Fatalf("count with filter: %v %d", err, n)
		}
		if n, err := q.CountAudit(ctx, "nobody", ""); err != nil || n != 0 {
			t.Fatalf("another account's entries leaked: %v %d", err, n)
		}
		return nil
	})
	// Retention drops the old entry; the fresh ones stay.
	tx(t, st, func(ctx context.Context, q *Q) error {
		if n, err := q.DeleteAuditBefore(ctx, now.Add(-time.Hour), 500); err != nil || n != 1 {
			t.Fatalf("delete before: %v %d", err, n)
		}
		if n, err := q.CountAudit(ctx, "u", ""); err != nil || n != 2 {
			t.Fatalf("after retention: %v %d", err, n)
		}
		return nil
	})
	// The entry shares the action's transaction: a rollback leaves no trace.
	err := st.InTx(context.Background(), func(ctx context.Context, q *Q) error {
		_ = q.InsertAudit(ctx, &domain.AuditEntry{ID: "a5", AccountID: "u", Action: domain.AuditClose, At: now})
		return errors.New("the action failed")
	})
	if err == nil {
		t.Fatal("the transaction must fail")
	}
	tx(t, st, func(ctx context.Context, q *Q) error {
		n, err := q.CountAudit(ctx, "u", "")
		if err != nil || n != 2 {
			t.Fatalf("a rolled back action was logged: %v %d", err, n)
		}
		return nil
	})
}

// An install from before version 4 receives audit_log from the migration,
// not from the first one: the rule the rate limiter learned the hard way.
func TestMigrateAddsAuditLogToAnOldDatabase(t *testing.T) {
	st, _ := openTest(t)
	ctx := context.Background()
	tx(t, st, func(ctx context.Context, q *Q) error {
		if _, err := q.exec(ctx, "DROP TABLE audit_log"); err != nil {
			return err
		}
		_, err := q.exec(ctx, "DELETE FROM schema_migrations WHERE version >= 4")
		return err
	})
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx(t, st, func(ctx context.Context, q *Q) error {
		if err := q.InsertAudit(ctx, &domain.AuditEntry{ID: "after-upgrade", AccountID: "u", Action: domain.AuditLogin, At: now}); err != nil {
			return err
		}
		n, err := q.CountAudit(ctx, "u", "")
		if err != nil || n != 1 {
			t.Fatalf("audit_log after the upgrade: %v %d", err, n)
		}
		return nil
	})
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestRateLimitCounters(t *testing.T) {
	st, _ := openTest(t)
	tx(t, st, func(ctx context.Context, q *Q) error {
		// Counting inside one window, restarting in the next.
		for i, want := range []int{1, 2, 3} {
			if n, err := q.HitRateLimit(ctx, "login", "ip:10.0.0.1", now); err != nil || n != want {
				t.Fatalf("hit %d: %v %d, want %d", i, err, n, want)
			}
		}
		// Scopes and clients are counted apart.
		if n, err := q.HitRateLimit(ctx, "mcp", "ip:10.0.0.1", now); err != nil || n != 1 {
			t.Fatalf("other scope: %v %d", err, n)
		}
		if n, err := q.HitRateLimit(ctx, "login", "ip:10.0.0.2", now); err != nil || n != 1 {
			t.Fatalf("other client: %v %d", err, n)
		}
		next := now.Add(time.Minute)
		if n, err := q.HitRateLimit(ctx, "login", "ip:10.0.0.1", next); err != nil || n != 1 {
			t.Fatalf("next window: %v %d, want 1", err, n)
		}
		if n, err := q.HitRateLimit(ctx, "login", "ip:10.0.0.1", next); err != nil || n != 2 {
			t.Fatalf("next window again: %v %d, want 2", err, n)
		}
		clients, err := q.CountRateLimitClients(ctx)
		if err != nil || clients["login"] != 2 || clients["mcp"] != 1 {
			t.Fatalf("clients: %v %v", clients, err)
		}
		// Only windows that ended are dropped.
		if n, err := q.PurgeRateLimits(ctx, now.Add(time.Minute)); err != nil || n != 2 {
			t.Fatalf("purge: %v %d, want 2", err, n)
		}
		if clients, err = q.CountRateLimitClients(ctx); err != nil || clients["login"] != 1 || clients["mcp"] != 0 {
			t.Fatalf("clients after purge: %v %v", clients, err)
		}
		return nil
	})
}

// A database born before the rate limiter has no rate_limits table; the
// migration that adds it must create it there. One release put the table into
// the first migration instead, so only fresh databases got it: the limiter on
// an existing install counted nothing and logged "no such table".
func TestMigrateAddsRateLimitsToAnOldDatabase(t *testing.T) {
	st, _ := openTest(t)
	ctx := context.Background()
	tx(t, st, func(ctx context.Context, q *Q) error {
		// What an install from before version 3 looks like: the table is
		// missing, and the migration bookkeeping stops at 2.
		if _, err := q.exec(ctx, "DROP TABLE rate_limits"); err != nil {
			return err
		}
		_, err := q.exec(ctx, "DELETE FROM schema_migrations WHERE version >= 3")
		return err
	})
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx(t, st, func(ctx context.Context, q *Q) error {
		if n, err := q.HitRateLimit(ctx, "login", "ip:10.0.0.1", now); err != nil || n != 1 {
			t.Fatalf("rate_limits after the upgrade: %v %d", err, n)
		}
		return nil
	})
}
