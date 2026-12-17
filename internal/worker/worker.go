// Package worker drives the build queue: it claims queued builds, watches
// running ones and cancels builds their artifact no longer wants.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/build"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/maintenance"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

type Deps struct {
	Svc           *artifacts.Service
	Store         store.Store
	Executor      build.Executor
	MaxRunning    int
	PollInterval  time.Duration
	TotalDeadline time.Duration
	// StagingTTL bounds a build whose source upload never completed.
	StagingTTL time.Duration
	// Maintenance is the storage janitor; nil means no pass runs from this
	// worker. It runs at the first tick and then every Retention.Interval;
	// the janitor itself lets only one replica run a period's pass.
	Maintenance *maintenance.Janitor
	// Metrics hears of builds this worker ended itself (failed or cancelled);
	// nil is fine. Successes are reported where the result is accepted.
	Metrics artifacts.Observer
	Log     *slog.Logger
	Now     func() time.Time
}

type Worker struct {
	d       Deps
	mu      sync.Mutex
	handles map[string]build.Handle
}

// New fills defaults and returns an idle worker.
func New(d Deps) *Worker {
	if d.MaxRunning <= 0 {
		d.MaxRunning = 2
	}
	if d.PollInterval <= 0 {
		d.PollInterval = 3 * time.Second
	}
	if d.TotalDeadline <= 0 {
		d.TotalDeadline = 10 * time.Minute
	}
	if d.StagingTTL <= 0 {
		d.StagingTTL = 10 * time.Minute
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Worker{d: d, handles: map[string]build.Handle{}}
}

func (w *Worker) now() time.Time { return w.d.Now().UTC() }

func (w *Worker) handle(id string) build.Handle {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.handles[id]
}

func (w *Worker) setHandle(id string, h build.Handle) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.handles[id] = h
}

func (w *Worker) forget(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if h, ok := w.handles[id]; ok {
		_ = h.Stop(context.Background())
		delete(w.handles, id)
	}
}

// Run ticks until the context is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	w.d.Log.InfoContext(ctx, "worker started", "executor", w.d.Executor.Name(), "max_running", w.d.MaxRunning)
	var nextMaintenance time.Time
	for {
		if err := w.Tick(ctx); err != nil && ctx.Err() == nil {
			w.d.Log.WarnContext(ctx, "tick failed", "err", err)
		}
		if w.d.Maintenance != nil && !w.now().Before(nextMaintenance) {
			if _, err := w.d.Maintenance.Run(ctx); err != nil && ctx.Err() == nil {
				w.d.Log.WarnContext(ctx, "maintenance pass failed", "err", err)
			}
			nextMaintenance = w.now().Add(w.d.Maintenance.Interval())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(w.d.PollInterval):
		}
	}
}

// Maintain runs the storage janitor once now, whatever the schedule.
func (w *Worker) Maintain(ctx context.Context) (maintenance.Report, error) {
	if w.d.Maintenance == nil {
		return maintenance.Report{}, nil
	}
	return w.d.Maintenance.Run(ctx)
}

// Ready fails when the loop has not completed a tick within maxLag.
func (w *Worker) Ready(ctx context.Context, maxLag time.Duration) error {
	var beat *time.Time
	err := w.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		beat, err = q.HeartbeatOf(ctx, "worker")
		return err
	})
	if err != nil || beat == nil || w.now().Sub(*beat) > maxLag {
		return errors.New("worker heartbeat is stale")
	}
	return nil
}

// Tick reconciles the queue once. Claims are committed before any render is
// launched, so a crash can only leave a build the next tick reattaches to or
// fails after the deadline — never a build nobody owns.
func (w *Worker) Tick(ctx context.Context) error {
	now := w.now()
	var launches []build.Job
	err := w.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		running, err := q.ListBuildsByStatus(ctx, domain.BuildRunning, 1000)
		if err != nil {
			return err
		}
		active := len(running)
		for i := range running {
			b := &running[i]
			a, err := q.GetArtifact(ctx, b.ArtifactID)
			if err != nil {
				return err
			}
			h := w.handle(b.ID)
			switch {
			case a.DeletedAt != nil:
				active--
				w.forget(b.ID)
				w.observe(b, domain.BuildCancelled, w.transition(ctx, q, b.ID, domain.BuildRunning, domain.BuildCancelled, "artifact was deleted"))
				continue
			case b.StartedAt != nil && now.Sub(*b.StartedAt) > w.d.TotalDeadline:
				active--
				w.forget(b.ID)
				w.observe(b, domain.BuildFailed, w.transition(ctx, q, b.ID, domain.BuildRunning, domain.BuildFailed, "build exceeded the total deadline"))
				continue
			}
			if h == nil {
				if att, ok := w.d.Executor.(build.Attacher); ok {
					if recovered, err := att.Attach(build.Job{BuildID: b.ID}); err == nil {
						w.setHandle(b.ID, recovered)
						h = recovered
					}
				}
				if h == nil {
					active--
					w.observe(b, domain.BuildFailed, w.transition(ctx, q, b.ID, domain.BuildRunning, domain.BuildFailed, "worker lost the render (restart?)"))
					continue
				}
			}
			res, err := h.Poll(ctx)
			if err != nil {
				w.d.Log.WarnContext(ctx, "could not poll the render", "build", b.ID, "err", err)
				continue
			}
			// The render posts its own result; a finished executor with the row
			// still running means the result was never accepted.
			switch res.State {
			case build.StateFailed, build.StateSucceeded:
				active--
				w.forget(b.ID)
				msg := res.Err
				if msg == "" {
					msg = "render finished without publishing a result"
				}
				w.observe(b, domain.BuildFailed, w.transition(ctx, q, b.ID, domain.BuildRunning, domain.BuildFailed, msg))
			}
		}

		staging, err := q.ListBuildsByStatus(ctx, domain.BuildStaging, 100)
		if err != nil {
			return err
		}
		for i := range staging {
			if now.Sub(staging[i].CreatedAt) > w.d.StagingTTL {
				w.observe(&staging[i], domain.BuildFailed, w.transition(ctx, q, staging[i].ID, domain.BuildStaging, domain.BuildFailed, "source upload did not complete"))
			}
		}

		free := w.d.MaxRunning - active
		for free > 0 {
			queued, err := q.ListBuildsByStatus(ctx, domain.BuildQueued, free*2+8)
			if err != nil {
				return err
			}
			claimed := 0
			for i := range queued {
				b := &queued[i]
				a, err := q.GetArtifact(ctx, b.ArtifactID)
				if err != nil {
					return err
				}
				// A newer revision or a deletion makes this build pointless.
				if a.DeletedAt != nil || a.DesiredBuildID == nil || *a.DesiredBuildID != b.ID {
					w.observe(b, domain.BuildCancelled, w.transition(ctx, q, b.ID, domain.BuildQueued, domain.BuildCancelled, "artifact deleted or revision superseded before starting"))
					continue
				}
				if err := q.SetBuildState(ctx, b.ID, domain.BuildQueued, domain.BuildRunning, &now, nil, ""); err != nil {
					if errors.Is(err, store.ErrNotApplied) {
						continue // another worker claimed it
					}
					return err
				}
				launches = append(launches, build.Job{BuildID: b.ID, Capability: w.d.Svc.Capability(b.ID)})
				if claimed++; claimed >= free {
					break
				}
			}
			// Stop when a pass claimed less than the free slots allowed: the
			// queue is drained up to superseded entries.
			if claimed < free || len(queued) < free*2+8 {
				break
			}
			free -= claimed
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, job := range launches {
		h, err := w.d.Executor.Start(ctx, job)
		if err != nil {
			w.fail(ctx, job.BuildID, "could not start the render: "+err.Error())
			continue
		}
		w.setHandle(job.BuildID, h)
	}
	return w.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		return q.Heartbeat(ctx, "worker", w.now())
	})
}

// transition records an outcome and reports whether the row moved; a row that
// already moved on is left alone.
func (w *Worker) transition(ctx context.Context, q *store.Q, id string, from, to domain.BuildStatus, msg string) bool {
	w.d.Log.InfoContext(ctx, "build "+string(to), "build", id, "reason", clip(msg, 200))
	err := q.SetBuildState(ctx, id, from, to, nil, ptr(w.now()), clip(msg, 200))
	if err != nil && !errors.Is(err, store.ErrNotApplied) {
		w.d.Log.WarnContext(ctx, "could not record build state", "build", id, "err", err)
	}
	return err == nil
}

// observe reports a build this worker ended, once its row has moved: a row
// that another writer (the renderer's error report) already failed is not
// counted twice. A build that never started has no duration.
func (w *Worker) observe(b *domain.Build, to domain.BuildStatus, moved bool) {
	if !moved || w.d.Metrics == nil || (to != domain.BuildFailed && to != domain.BuildCancelled) {
		return
	}
	var took time.Duration
	if b.StartedAt != nil {
		took = w.now().Sub(*b.StartedAt)
	}
	w.d.Metrics.RenderDone(string(to), took)
}

func (w *Worker) fail(ctx context.Context, id, msg string) {
	now := w.now()
	moved := false
	_ = w.d.Store.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		moved = q.SetBuildState(ctx, id, domain.BuildRunning, domain.BuildFailed, nil, &now, clip(msg, 16000)) == nil
		return nil
	})
	w.observe(&domain.Build{ID: id, StartedAt: &now}, domain.BuildFailed, moved)
}

func ptr(t time.Time) *time.Time { return &t }

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
