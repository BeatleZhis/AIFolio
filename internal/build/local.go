package build

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/BeatleZhis/AIFolio/internal/render"
)

// Local runs renders as subprocesses of the worker itself. It is meant for
// development and tests: the host gets no isolation from the renderer, so
// production uses the Kubernetes Job executor.
type Local struct {
	Transfer Transfer
	// WorkRoot is the parent of per-build work directories; empty means the system temp dir.
	WorkRoot string
	Options  render.Options
	Log      *slog.Logger
}

// Name identifies the executor.
func (l *Local) Name() string { return "local" }

type localHandle struct {
	done   chan struct{}
	cancel context.CancelFunc
	mu     sync.Mutex
	result Result
}

func (h *localHandle) Poll(context.Context) (Result, error) {
	select {
	case <-h.done:
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.result, nil
	default:
		return Result{State: StateRunning}, nil
	}
}

func (h *localHandle) Stop(context.Context) error {
	h.cancel()
	return nil
}

// Start launches the render in the background; the claim is already durable.
func (l *Local) Start(ctx context.Context, job Job) (Handle, error) {
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	h := &localHandle{done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(h.done)
		result := l.run(runCtx, job)
		h.mu.Lock()
		h.result = result
		h.mu.Unlock()
	}()
	return h, nil
}

func (l *Local) run(ctx context.Context, job Job) Result {
	work, err := os.MkdirTemp(l.WorkRoot, "aifolio-build-")
	if err != nil {
		return failed("could not create a work directory")
	}
	defer os.RemoveAll(work)
	source, err := l.Transfer.FetchSource(ctx, job.BuildID, job.Capability)
	if err != nil {
		return failed("could not fetch the source: %v", err)
	}
	page, err := render.Run(ctx, work, source, l.Options)
	if err != nil {
		if reportErr := l.Transfer.PutError(ctx, job.BuildID, job.Capability, err.Error()); reportErr != nil {
			return failed("render failed (%v) and the failure could not be reported: %v", err, reportErr)
		}
		return failed("render failed: %v", err)
	}
	if err := l.Transfer.PutResult(ctx, job.BuildID, job.Capability, page); err != nil {
		return failed("could not store the result: %v", err)
	}
	return Result{State: StateSucceeded}
}

func failed(format string, args ...any) Result {
	return Result{State: StateFailed, Err: fmt.Sprintf(format, args...)}
}
