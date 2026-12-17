package maintenance

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

func TestPolicyOnDisk(t *testing.T) {
	st, blobs := newDisk(t)
	exercise(t, st, blobs)
}

// Two replicas may run the same pass at once when a lease overlaps: the
// metadata changes are compare-and-set, so a row is freed once and its quota
// is returned once.
func TestTwoReplicasFreeEachRowOnce(t *testing.T) {
	st, blobs := newDisk(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(3 * time.Hour)
	day := 24 * time.Hour
	user, artifact := domain.NewID(), domain.NewID()
	if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if _, err := q.UpsertUser(ctx, &domain.User{ID: user, Email: "two@example.com", CreatedAt: at}); err != nil {
			return err
		}
		return q.InsertArtifact(ctx, &domain.Artifact{ID: artifact, OwnerID: user, ConnectionID: "c", Format: domain.FormatMarkdown,
			Visibility: domain.VisibilityLink, Version: 1, CreatedAt: at.Add(-40 * day), UpdatedAt: at})
	}); err != nil {
		t.Fatal(err)
	}
	var want int64
	for i := 0; i < 20; i++ {
		id := domain.NewID()
		size := int64(100 + i)
		want += size
		fin := at.Add(-10 * day)
		if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
			return q.InsertBuild(ctx, &domain.Build{ID: id, ArtifactID: artifact, Status: domain.BuildFailed, Error: "x", FinishedAt: &fin, CreatedAt: fin,
				SourceInline: []byte(strings.Repeat("s", int(size))), SourceSize: size, SHA256: "s", Idempotency: "i" + id, RequestHash: "r"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	policy := Config{Interval: time.Hour, FailedBuilds: 7 * day, ClosedArtifacts: 30 * day, OrphanGrace: time.Hour}
	var (
		mu       sync.Mutex
		returned int64
		cleared  int
		errs     []error
		wg       sync.WaitGroup
	)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j := New(Deps{Store: st, Bodies: blobs, Retention: policy, Log: quiet(), Now: func() time.Time { return at }})
			var rep Report
			if _, err := j.forget(ctx, at, &rep); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
				return
			}
			mu.Lock()
			returned += rep.BytesReturned
			cleared += rep.BuildsCleared
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(errs) != 0 {
		t.Fatalf("concurrent passes failed: %v", errs)
	}
	if cleared != 20 || returned != want {
		t.Fatalf("cleared %d rows and returned %d bytes; want 20 and %d", cleared, returned, want)
	}
	var u *domain.User
	if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		u, err = q.GetUser(ctx, user)
		// The quota is clamped at zero: nothing was charged for these rows, so
		// twenty returns would have shown as a negative number had it not been.
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if u.BytesUsed != 0 {
		t.Fatalf("quota below zero: %d", u.BytesUsed)
	}
}
