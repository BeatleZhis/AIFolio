package artifacts

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

type fixture struct {
	svc *Service
	st  store.Store
}

func newFixture(t *testing.T, limit int) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), store.MetaConfig{Driver: "sqlite", SQLitePath: filepath.Join(dir, "meta.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	blobs, err := store.NewDiskBlobs(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{svc: New(Deps{Store: st, Bodies: &store.Bodies{Blobs: blobs, InlineMax: 1 << 20},
		Limits: domain.Limits{MaxVersionsPerArtifact: limit}, BaseURL: "http://aifolio.test", Now: time.Now}),
		st: st}
}

// seed writes n successful revisions with content, oldest first; the
// artifact serves revision publishedIdx.
func (f *fixture) seed(t *testing.T, n, publishedIdx int) (artifactID string, builds []string) {
	t.Helper()
	now := time.Now().UTC()
	err := f.st.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		if _, err := q.UpsertUser(ctx, &domain.User{ID: "u", Email: "u@example.com", CreatedAt: now}); err != nil {
			return err
		}
		artifactID = domain.NewID()
		// Seeded content is charged the way the service charges it.
		if _, err := q.AddUserBytes(ctx, "u", int64(n)*(19+4), 0); err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			builds = append(builds, domain.NewID())
		}
		// The artifact row must exist before the builds that reference it.
		published, desired := "none", builds[n-1]
		if publishedIdx >= 0 {
			published = builds[publishedIdx]
		}
		if err := q.InsertArtifact(ctx, &domain.Artifact{ID: artifactID, OwnerID: "u", ConnectionID: "c", Format: domain.FormatMarkdown,
			Visibility: domain.VisibilityLink, Version: 1, DesiredBuildID: &desired, PublishedBuildID: &published, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		for i, id := range builds {
			b := &domain.Build{ID: id, ArtifactID: artifactID, Status: domain.BuildSucceeded, SHA256: "s", Idempotency: "i" + id,
				RequestHash: "r", CreatedAt: now.Add(time.Duration(i) * time.Second), FinishedAt: &now,
				SourceInline: []byte("source-source-source"), SourceSize: 19, HTMLInline: []byte("html"), HTMLSize: 4}
			if err := q.InsertBuild(ctx, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return artifactID, builds
}

// The newest revisions are kept up to the limit, the published one always is,
// and everything else becomes a tombstone with its quota refunded.
func TestPruneRevisionsKeepsPublished(t *testing.T) {
	f := newFixture(t, 3)
	artifactID, builds := f.seed(t, 6, 0)
	var cleared []domain.Build
	err := f.st.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		a, err := q.GetArtifact(ctx, artifactID)
		if err != nil {
			return err
		}
		cleared, err = f.svc.pruneRevisions(ctx, q, a)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// Six revisions, limit three: the three newest and the published oldest stay.
	if len(cleared) != 2 {
		t.Fatalf("two revisions must be cleared, got %d", len(cleared))
	}
	statuses := map[domain.BuildStatus]int{}
	err = f.st.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		for i, id := range builds {
			b, err := q.GetBuild(ctx, id)
			if err != nil {
				return err
			}
			want := domain.BuildSucceeded
			if i == 1 || i == 2 {
				want = domain.BuildPruned
			}
			if b.Status != want {
				t.Fatalf("revision %d: status %s, want %s", i, b.Status, want)
			}
			if want == domain.BuildPruned && (b.SourceSize != 0 || b.HTMLSize != 0) {
				t.Fatalf("revision %d must lose its content: %+v", i, b)
			}
			statuses[b.Status]++
		}
		u, err := q.GetUser(ctx, "u")
		if err != nil {
			return err
		}
		if want := int64(4 * (19 + 4)); u.BytesUsed != want {
			t.Fatalf("quota must cover four revisions: used=%d want=%d", u.BytesUsed, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A second pass is a no-op.
	err = f.st.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		a, err := q.GetArtifact(ctx, artifactID)
		if err != nil {
			return err
		}
		cleared, err = f.svc.pruneRevisions(ctx, q, a)
		return err
	})
	if err != nil || len(cleared) != 0 {
		t.Fatalf("second pass: %v cleared=%d", err, len(cleared))
	}
}

// Zero disables the limit.
func TestPruneRevisionsDisabled(t *testing.T) {
	f := newFixture(t, 0)
	artifactID, _ := f.seed(t, 6, -1)
	err := f.st.InTx(context.Background(), func(ctx context.Context, q *store.Q) error {
		a, err := q.GetArtifact(ctx, artifactID)
		if err != nil {
			return err
		}
		cleared, err := f.svc.pruneRevisions(ctx, q, a)
		if err != nil || len(cleared) != 0 {
			t.Fatalf("disabled limit cleared %d revisions: %v", len(cleared), err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Quota accounting: an html revision stores one body, a rendered one two.
func TestStoredBytes(t *testing.T) {
	shared := "results/x/index.html"
	if got := storedBytes(&domain.Build{SourceKey: shared, HTMLKey: shared, SourceSize: 50, HTMLSize: 50}); got != 50 {
		t.Fatalf("html revision with a blob: %d", got)
	}
	if got := storedBytes(&domain.Build{SourceInline: []byte("<html>"), HTMLInline: []byte("<html>"), SourceSize: 6, HTMLSize: 6}); got != 6 {
		t.Fatalf("inline html revision: %d", got)
	}
	if got := storedBytes(&domain.Build{SourceInline: []byte("zip"), SourceSize: 3, HTMLInline: []byte("<html>"), HTMLSize: 6}); got != 9 {
		t.Fatalf("rendered revision: %d", got)
	}
	if got := storedBytes(&domain.Build{SourceSize: 3}); got != 3 {
		t.Fatalf("source only: %d", got)
	}
}
