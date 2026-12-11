// Package build defines how a queued build is executed: in-process on the
// worker, or as an isolated Kubernetes Job.
package build

import "context"

// Job is the unit of work handed to an executor.
type Job struct {
	BuildID string
	// Capability is the HMAC token that authorizes the transfer endpoints
	// for exactly this build and nothing else.
	Capability string
}

type State int

const (
	StateRunning State = iota
	StateSucceeded
	StateFailed
)

// Result is the executor's current view of a job.
type Result struct {
	State State
	// Err explains a failed or unproductive run; empty otherwise.
	Err string
}

type Handle interface {
	Poll(ctx context.Context) (Result, error)
	Stop(ctx context.Context) error
}

type Executor interface {
	Name() string
	Start(ctx context.Context, job Job) (Handle, error)
}

// Attacher recovers a handle to work an earlier process started, after a
// worker restart. Executors that cannot recover simply do not implement it.
type Attacher interface {
	Attach(job Job) (Handle, error)
}

// Transfer moves a build's source and result between the worker (or the
// containers of a render Job) and the service, authorized by the capability.
type Transfer interface {
	FetchSource(ctx context.Context, buildID, capability string) ([]byte, error)
	PutResult(ctx context.Context, buildID, capability string, html []byte) error
	PutError(ctx context.Context, buildID, capability, message string) error
}
