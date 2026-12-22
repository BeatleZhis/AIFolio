package maintenance

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

func newDisk(t *testing.T) (store.Store, store.BlobStore) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, store.MetaConfig{Driver: "sqlite", SQLitePath: filepath.Join(dir, "meta.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	blobs, err := store.NewDiskBlobs(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, blobs
}

// exercise walks the whole policy against any storage preset. The janitor's
// clock is moved instead of the objects' timestamps, which no blob store lets
// one backdate: a run "ten minutes later" sees every object as young, a run
// "two hours later" sees them all as old.
func exercise(t *testing.T, st store.Store, blobs store.BlobStore) {
	t.Helper()
	ctx := context.Background()
	real := time.Now().UTC()
	day := 24 * time.Hour
	// Rows are seeded relative to a clock three hours ahead of the wall clock.
	at := real.Add(3 * time.Hour)
	user := domain.NewID()
	const charged = 10 + 6 + 8 + 30 + 27 + 5
	open, old, young := domain.NewID(), domain.NewID(), domain.NewID()
	f1, f2, c1, pub, db, yb := domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID()
	kF1, kC1, kPS, kPH, kDS, kDH := "documents/"+open+"/"+f1+"/source.qmd", "documents/"+open+"/"+c1+"/source.qmd",
		"documents/"+open+"/"+pub+"/source.qmd", "results/"+pub+"/index.html",
		"documents/"+old+"/"+db+"/source.qmd", "results/"+db+"/index.html"
	o1, o2 := "results/orphan-1/index.html", "results/orphan-2/index.html"
	fin := func(d time.Duration) *time.Time { v := at.Add(-d); return &v }
	ago := func(d time.Duration) time.Time { return at.Add(-d) }
	err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if _, err := q.UpsertUser(ctx, &domain.User{ID: user, Email: "janitor@example.com", CreatedAt: at, BytesUsed: charged}); err != nil {
			return err
		}
		for _, a := range []*domain.Artifact{
			{ID: open, OwnerID: user, ConnectionID: "c", Title: "Отчёт", Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, PublishedBuildID: &pub, CreatedAt: at.Add(-40 * day), UpdatedAt: at},
			// Closed 31 days ago: past the window, to be deleted for good.
			{ID: old, OwnerID: user, ConnectionID: "c", Title: "Старое", Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, PublishedBuildID: &db, CreatedAt: at.Add(-60 * day), UpdatedAt: at, DeletedAt: fin(31 * day)},
			// Closed 5 days ago: still restorable, kept whole.
			{ID: young, OwnerID: user, ConnectionID: "c", Title: "Свежее", Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, PublishedBuildID: &yb, CreatedAt: at.Add(-20 * day), UpdatedAt: at, DeletedAt: fin(5 * day)},
		} {
			if err := q.InsertArtifact(ctx, a); err != nil {
				return err
			}
		}
		for _, b := range []*domain.Build{
			// Failed 8 days ago: an external source and an error text.
			{ID: f1, ArtifactID: open, Status: domain.BuildFailed, Error: "quarto exploded", FinishedAt: fin(8 * day), CreatedAt: ago(8 * day), SourceKey: kF1, SourceSize: 10, SHA256: "s", Idempotency: "i1", RequestHash: "r"},
			// Failed 2 days ago: inside the window, kept.
			{ID: f2, ArtifactID: open, Status: domain.BuildFailed, Error: "recent", FinishedAt: fin(2 * day), CreatedAt: ago(2 * day), SourceInline: []byte("source"), SourceSize: 6, SHA256: "s", Idempotency: "i2", RequestHash: "r"},
			// Cancelled before it started 10 days ago: age counts from the creation.
			{ID: c1, ArtifactID: open, Status: domain.BuildCancelled, CreatedAt: ago(10 * day), SourceKey: kC1, SourceSize: 8, SHA256: "s", Idempotency: "i3", RequestHash: "r"},
			{ID: pub, ArtifactID: open, Status: domain.BuildSucceeded, FinishedAt: fin(9 * day), CreatedAt: ago(9 * day), SourceKey: kPS, SourceSize: 10, HTMLKey: kPH, HTMLSize: 20, SHA256: "s", Idempotency: "i4", RequestHash: "r"},
			{ID: db, ArtifactID: old, Status: domain.BuildSucceeded, FinishedAt: fin(35 * day), CreatedAt: ago(35 * day), SourceKey: kDS, SourceSize: 12, HTMLKey: kDH, HTMLSize: 15, SHA256: "s", Idempotency: "i5", RequestHash: "r"},
			{ID: yb, ArtifactID: young, Status: domain.BuildSucceeded, FinishedAt: fin(10 * day), CreatedAt: ago(10 * day), SourceInline: []byte("notes"), SourceSize: 5, SHA256: "s", Idempotency: "i6", RequestHash: "r"},
		} {
			if err := q.InsertBuild(ctx, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key, body := range map[string]string{kF1: "0123456789", kC1: "12345678", kPS: "0123456789", kPH: strings.Repeat("h", 20),
		kDS: "012345678901", kDH: strings.Repeat("x", 15), o1: "orphan one", o2: "orphan two"} {
		if _, err := blobs.Put(ctx, key, strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	policy := Config{Interval: time.Hour, FailedBuilds: 7 * day, ClosedArtifacts: 30 * day, OrphanGrace: time.Hour, Audit: 30 * day}
	// One audit entry is past its retention, one is fresh.
	oldEntry, newEntry := domain.NewID(), domain.NewID()
	if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if err := q.InsertAudit(ctx, &domain.AuditEntry{ID: oldEntry, AccountID: user, Action: domain.AuditLogin, At: at.Add(-31 * day)}); err != nil {
			return err
		}
		return q.InsertAudit(ctx, &domain.AuditEntry{ID: newEntry, AccountID: user, Action: domain.AuditClose, At: at.Add(-time.Minute)})
	}); err != nil {
		t.Fatal(err)
	}
	janitor := func(clock time.Time) *Janitor {
		return New(Deps{Store: st, Bodies: blobs, Retention: policy, Log: quiet(), Now: func() time.Time { return clock }})
	}
	keys := func() []string {
		t.Helper()
		objects, err := blobs.List(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, o := range objects {
			out = append(out, o.Key)
		}
		return out
	}
	userBytes := func() int64 {
		t.Helper()
		var u *domain.User
		if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
			var err error
			u, err = q.GetUser(ctx, user)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return u.BytesUsed
	}

	// Ten minutes later: the retention rules apply, the orphans are still too
	// young to be sure nobody is uploading them.
	rep, err := janitor(real.Add(10 * time.Minute)).Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Claimed || rep.BuildsCleared != 2 || rep.ArtifactsDeleted != 1 || rep.OrphansDeleted != 0 || len(rep.Problems) != 0 || rep.AuditDeleted != 1 {
		t.Fatalf("first pass: %+v", rep)
	}
	if n, err := countAudit(st, user); err != nil || n != 1 {
		t.Fatalf("the pass must drop only the entry past its retention: %v %d", err, n)
	}
	// f1 (10) + c1 (8) were freed; the closed artifact took its revision (27) with it.
	if rep.BytesReturned != 45 || userBytes() != charged-45 {
		t.Fatalf("quota: returned %d, user left with %d; want 45 and %d", rep.BytesReturned, userBytes(), charged-45)
	}
	if got := strings.Join(keys(), " "); got != strings.Join([]string{kPS, kPH, o1, o2}, " ") {
		t.Fatalf("objects after the first pass: %v", got)
	}
	var (
		f1Row, f2Row *domain.Build
		oldGone      bool
	)
	if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		if f1Row, err = q.GetBuild(ctx, f1); err != nil {
			return err
		}
		if f2Row, err = q.GetBuild(ctx, f2); err != nil {
			return err
		}
		_, err = q.GetArtifact(ctx, old)
		oldGone = domain.IsKind(err, domain.KindNotFound)
		if !oldGone && err != nil {
			return err
		}
		if rows, err := q.ListBuildsOf(ctx, old); err != nil || len(rows) != 0 {
			t.Fatalf("the deleted artifact kept its builds: %v %+v", err, rows)
		}
		if a, err := q.GetArtifact(ctx, young); err != nil || a.DeletedAt == nil {
			t.Fatalf("a closed link inside the window was touched: %v %+v", err, a)
		}
		if rows, err := q.ListBuildsOf(ctx, young); err != nil || len(rows) != 1 || rows[0].SourceSize != 5 {
			t.Fatalf("the young closed artifact lost its revision: %v %+v", err, rows)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !oldGone {
		t.Fatal("the artifact closed 31 days ago is still there")
	}
	// The row of the failed build stays, as a row: its status is its own, the body and the error are gone.
	if f1Row.Status != domain.BuildFailed || f1Row.Error != "" || f1Row.SourceKey != "" || f1Row.SourceSize != 0 || f1Row.SourceInline != nil {
		t.Fatalf("cleared failed build: %+v", f1Row)
	}
	if f2Row.Error != "recent" || f2Row.SourceSize != 6 {
		t.Fatalf("a recent failure was touched: %+v", f2Row)
	}

	// Inside the period nothing runs at all.
	if rep, err = janitor(real.Add(30 * time.Minute)).Run(ctx); err != nil || rep.Claimed {
		t.Fatalf("a second pass ran inside the period: %+v %v", rep, err)
	}

	// Two hours later: the metadata rules find nothing new, the orphans are
	// old enough now.
	rep, err = janitor(real.Add(2 * time.Hour)).Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Claimed || rep.BuildsCleared != 0 || rep.ArtifactsDeleted != 0 || rep.OrphansDeleted != 2 || rep.BytesReturned != 0 || len(rep.Problems) != 0 || rep.AuditDeleted != 0 {
		t.Fatalf("second pass: %+v", rep)
	}
	if got := strings.Join(keys(), " "); got != strings.Join([]string{kPS, kPH}, " ") {
		t.Fatalf("objects after the second pass: %v", got)
	}
	if userBytes() != charged-45 {
		t.Fatalf("the quota moved on a pass that had nothing to do: %d", userBytes())
	}
	// The published revision still reads.
	if body, err := blobs.Get(ctx, kPH); err != nil || len(body) != 20 {
		t.Fatalf("the published body is gone: %v %d", err, len(body))
	}

	// A pass that is switched off never claims.
	off := New(Deps{Store: st, Bodies: blobs, Retention: Config{Interval: 0}, Log: quiet(), Now: func() time.Time { return real.Add(9 * time.Hour) }})
	if rep, err = off.Run(ctx); err != nil || rep.Claimed {
		t.Fatalf("a switched-off pass ran: %+v %v", rep, err)
	}
}

// countAudit is how many audit entries the account has.
func countAudit(st store.Store, account string) (int, error) {
	var n int
	err := st.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		var err error
		n, err = q.CountAudit(ctx, account, "")
		return err
	})
	return n, err
}

// quiet is a logger that prints nothing.
func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
