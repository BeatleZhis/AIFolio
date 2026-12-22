// Package maintenance is the worker's storage janitor: a periodic pass that
// frees what nobody needs any more. It forgets the bodies and error text of
// failed and cancelled builds after a while, deletes artifacts whose links
// stayed closed past the restore window (with their builds and bodies), and
// removes objects in the blob store that no build refers to. Every step
// returns the owner's quota, is idempotent, and is safe to run from two
// worker replicas at once: the metadata changes are compare-and-set, and one
// pass per period is claimed in the database.
package maintenance

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/store"
)

// Config is the retention policy: how often the pass runs and what it may forget.
type Config struct {
	// Interval is the period between passes; 0 switches the pass off.
	Interval time.Duration
	// FailedBuilds is how long a failed or cancelled build keeps its source and
	// error text; 0 keeps them forever.
	FailedBuilds time.Duration
	// ClosedArtifacts is how long a closed link can be restored before the
	// artifact is deleted for good.
	ClosedArtifacts time.Duration
	// OrphanGrace is how long an unreferenced object must exist before it is
	// deleted: an upload in progress is unreferenced until its build row
	// refers to it.
	OrphanGrace time.Duration
	// RateLimitWindow is the rate limiter's window; the pass drops the counter
	// rows of windows that ended. 0 leaves them alone.
	RateLimitWindow time.Duration
	// Audit is how long audit entries are kept; 0 keeps them forever.
	Audit time.Duration
}

// batchSize bounds one pass's work on each rule; what is left waits for the
// next pass.
const batchSize = 500

// Deps is what the janitor needs.
type Deps struct {
	Store     store.Store
	Bodies    store.BlobStore
	Retention Config
	Log       *slog.Logger
	Now       func() time.Time
}

// Report is what one call did.
type Report struct {
	// Claimed is false when another replica ran this period's pass, or the
	// previous one ran less than Interval ago: nothing was done.
	Claimed          bool
	BuildsCleared    int
	ArtifactsDeleted int
	OrphansDeleted   int
	// RateWindows is the expired rate-limit windows dropped.
	RateWindows int64
	// AuditDeleted is the audit entries past their retention dropped.
	AuditDeleted int64
	// BytesReturned is the quota given back to the owners.
	BytesReturned int64
	// Problems are bodies that could not be deleted; they stay as orphans and
	// the next pass tries again.
	Problems []string
}

// Janitor runs the pass.
type Janitor struct{ d Deps }

// Interval is the period between passes; 0 means the pass is off.
func (j *Janitor) Interval() time.Duration { return j.d.Retention.Interval }

// New fills defaults and returns an idle janitor.
func New(d Deps) *Janitor {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Janitor{d: d}
}

// Run claims this period's pass and, if it wins, runs it once. A lost claim is
// not an error: the pass simply did not run here.
func (j *Janitor) Run(ctx context.Context) (Report, error) {
	var rep Report
	r := j.d.Retention
	if r.Interval <= 0 {
		return rep, nil
	}
	now := j.d.Now().UTC()
	var claimed bool
	if err := j.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		claimed, err = q.ClaimMaintenance(ctx, now, r.Interval)
		return err
	}); err != nil {
		return rep, err
	}
	if !claimed {
		return rep, nil
	}
	rep.Claimed = true
	keys, err := j.forget(ctx, now, &rep)
	if err != nil {
		return rep, err
	}
	j.drop(ctx, keys, &rep)
	if err := j.sweepOrphans(ctx, now, &rep); err != nil {
		return rep, err
	}
	j.d.Log.InfoContext(ctx, "maintenance pass", "builds_cleared", rep.BuildsCleared,
		"artifacts_deleted", rep.ArtifactsDeleted, "orphans_deleted", rep.OrphansDeleted,
		"rate_windows", rep.RateWindows, "bytes_returned", rep.BytesReturned, "problems", len(rep.Problems))
	return rep, nil
}

// forget changes the metadata in one transaction and returns the object keys
// whose bodies are free to delete once it has committed. Each change is a
// compare-and-set: a row another pass already handled is skipped, and its
// quota is not returned a second time.
func (j *Janitor) forget(ctx context.Context, now time.Time, rep *Report) ([]string, error) {
	r := j.d.Retention
	var keys []string
	err := j.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		keys = nil
		if r.FailedBuilds > 0 {
			builds, err := q.ListFinishedBuildsBefore(ctx, now.Add(-r.FailedBuilds), batchSize)
			if err != nil {
				return err
			}
			for i := range builds {
				b := &builds[i]
				// The row keeps its status; only what it holds is freed.
				owner, err := q.GetArtifact(ctx, b.ArtifactID)
				if err != nil {
					return err
				}
				if err := q.ClearBuildBodiesTo(ctx, b.ID, b.Status, b.Status); err != nil {
					if errors.Is(err, store.ErrNotApplied) {
						continue
					}
					return err
				}
				if _, err := q.AddUserBytes(ctx, owner.OwnerID, -b.StoredBytes(), 0); err != nil {
					return err
				}
				rep.BytesReturned += b.StoredBytes()
				rep.BuildsCleared++
				keys = append(keys, b.SourceKey, b.HTMLKey)
			}
		}
		arts, err := q.ListClosedBefore(ctx, now.Add(-r.ClosedArtifacts), batchSize)
		if err != nil {
			return err
		}
		for i := range arts {
			a := &arts[i]
			builds, err := q.ListBuildsOf(ctx, a.ID)
			if err != nil {
				return err
			}
			if err := q.DeleteArtifact(ctx, a.ID, now.Add(-r.ClosedArtifacts)); err != nil {
				if errors.Is(err, store.ErrNotApplied) {
					continue // restored meanwhile, or deleted by a concurrent pass
				}
				return err
			}
			var freed int64
			for k := range builds {
				freed += builds[k].StoredBytes()
				keys = append(keys, builds[k].SourceKey, builds[k].HTMLKey)
			}
			if _, err := q.AddUserBytes(ctx, a.OwnerID, -freed, 0); err != nil {
				return err
			}
			rep.BytesReturned += freed
			rep.ArtifactsDeleted++
		}
		if r.RateLimitWindow > 0 {
			if n, err := q.PurgeRateLimits(ctx, now.Add(-r.RateLimitWindow)); err != nil {
				return err
			} else {
				rep.RateWindows = n
			}
		}
		if r.Audit > 0 {
			n, err := q.DeleteAuditBefore(ctx, now.Add(-r.Audit), batchSize)
			if err != nil {
				return err
			}
			rep.AuditDeleted = n
		}
		return nil
	})
	return keys, err
}

// drop deletes the bodies the committed transaction has freed. A failure is
// logged and left alone: the object is an orphan now, and the orphan sweep
// (this pass or the next) removes it.
func (j *Janitor) drop(ctx context.Context, keys []string, rep *Report) {
	for _, key := range keys {
		if key == "" {
			continue
		}
		if err := j.d.Bodies.Delete(ctx, key); err != nil {
			j.d.Log.WarnContext(ctx, "could not delete a freed body", "key", key, "err", err)
			rep.Problems = append(rep.Problems, key)
		}
	}
}

// sweepOrphans deletes objects no build refers to, once they are older than
// the grace period: an upload in progress is unreferenced until its build
// row refers to it, and a body freed a moment ago may still be awaiting its
// delete. An object without a modification time is left alone.
func (j *Janitor) sweepOrphans(ctx context.Context, now time.Time, rep *Report) error {
	var refs []store.BuildBodyRef
	if err := j.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		refs, err = q.BuildBodyRefs(ctx)
		return err
	}); err != nil {
		return err
	}
	referenced := make(map[string]struct{}, len(refs))
	for _, r := range refs {
		if r.SourceKey != "" {
			referenced[r.SourceKey] = struct{}{}
		}
		if r.HTMLKey != "" {
			referenced[r.HTMLKey] = struct{}{}
		}
	}
	objects, err := j.d.Bodies.List(ctx, "")
	if err != nil {
		return err
	}
	grace := j.d.Retention.OrphanGrace
	for _, o := range objects {
		if _, ok := referenced[o.Key]; ok {
			continue
		}
		if o.ModTime.IsZero() || now.Sub(o.ModTime) < grace {
			continue
		}
		if err := j.d.Bodies.Delete(ctx, o.Key); err != nil {
			j.d.Log.WarnContext(ctx, "could not delete an orphan", "key", o.Key, "err", err)
			rep.Problems = append(rep.Problems, o.Key)
			continue
		}
		rep.OrphansDeleted++
	}
	return nil
}
