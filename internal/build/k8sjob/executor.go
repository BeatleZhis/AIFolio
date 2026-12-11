package k8sjob

import (
	"context"
	"errors"
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/BeatleZhis/AIFolio/internal/build"
)

// The outcome strings are fixed so that the worker can store and compare
// them.
const (
	errRenderFailed      = "render Job failed"
	errRenderDisappeared = "render Job disappeared"
)

var (
	_ build.Executor = (*Executor)(nil)
	_ build.Attacher = (*Executor)(nil)
	_ build.Handle   = (*handle)(nil)
)

// Executor runs builds as Jobs in one namespace of a Kubernetes cluster.
type Executor struct {
	jobs batchclient.JobInterface
	opts Options
}

// NewExecutor connects to the cluster the process runs in and falls back to
// the default kubeconfig ($KUBECONFIG, then ~/.kube/config) outside a
// cluster, which is what local development needs.
func NewExecutor(o Options) (*Executor, error) {
	// Fail at startup on a bad configuration rather than on the first build.
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("invalid k8sjob options: %w", err)
	}
	// A misconfigured in-cluster setup (unreadable token file) would
	// otherwise be reported as a missing kubeconfig; name both causes.
	cfg, inClusterErr := rest.InClusterConfig()
	if inClusterErr != nil {
		var err error
		if cfg, err = kubeconfig(); err != nil {
			return nil, fmt.Errorf("kubernetes client config: not in a cluster (%v) and no usable kubeconfig: %w", inClusterErr, err)
		}
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("kubernetes client: %w", err)
	}
	return &Executor{jobs: client.BatchV1().Jobs(o.Namespace), opts: o}, nil
}

// kubeconfig loads the default kubeconfig without prompts.
func kubeconfig() (*rest.Config, error) {
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{},
	)
	return loader.ClientConfig()
}

// Name implements build.Executor.
func (e *Executor) Name() string { return executorName }

// Start creates the Job for a build and returns a handle to it. Creation is
// idempotent by name: a Job that already exists for this build id is the
// same build, left behind by an earlier attempt, and is adopted as is.
func (e *Executor) Start(ctx context.Context, job build.Job) (build.Handle, error) {
	name, err := e.attachable(job)
	if err != nil {
		return nil, err
	}
	manifest, err := JobManifest(job, e.opts)
	if err != nil {
		return nil, err
	}
	if _, err := e.jobs.Create(ctx, manifest, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		// The manifest carries the capability token, so only the Job's name
		// and the API server's status go into the error.
		return nil, fmt.Errorf("create render job %s/%s: %w", e.opts.Namespace, manifest.Name, err)
	}
	return &handle{jobs: e.jobs, namespace: e.opts.Namespace, name: name}, nil
}

// Attach returns a handle to the Job an earlier process started for a
// build, so that a restarted worker keeps watching builds that are still
// running. It neither creates nor recreates anything and does not talk to
// the API: a Job that is gone is reported by Poll as a failure.
func (e *Executor) Attach(job build.Job) (build.Handle, error) {
	name, err := e.attachable(job)
	if err != nil {
		return nil, err
	}
	return &handle{jobs: e.jobs, namespace: e.opts.Namespace, name: name}, nil
}

// attachable checks what Start and Attach both need: an executor to talk
// through and a build id to derive the Job name from.
func (e *Executor) attachable(job build.Job) (string, error) {
	if e == nil || e.jobs == nil {
		return "", errors.New("k8sjob executor is not initialised: use NewExecutor")
	}
	if job.BuildID == "" {
		return "", errNoBuildID
	}
	return jobName(job.BuildID), nil
}

// handle is the worker's view of one Job.
type handle struct {
	jobs      batchclient.JobInterface
	namespace string
	name      string
}

// Poll implements build.Handle.
func (h *handle) Poll(ctx context.Context) (build.Result, error) {
	job, err := h.jobs.Get(ctx, h.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return build.Result{State: build.StateFailed, Err: errRenderDisappeared}, nil
	}
	if err != nil {
		return build.Result{}, fmt.Errorf("get render job %s/%s: %w", h.namespace, h.name, err)
	}
	switch {
	// The counters are the authoritative outcome. The conditions cover the
	// one case they miss: a pod killed by the Job's active deadline is
	// deleted before it can be counted as failed.
	case job.Status.Failed > 0 || hasTrueCondition(job, batchv1.JobFailed):
		return build.Result{State: build.StateFailed, Err: errRenderFailed}, nil
	case job.Status.Succeeded > 0 || hasTrueCondition(job, batchv1.JobComplete):
		return build.Result{State: build.StateSucceeded}, nil
	}
	return build.Result{State: build.StateRunning}, nil
}

// Stop implements build.Handle. The Job and its pods are removed in the
// background; a Job that is already gone is as good as stopped.
func (h *handle) Stop(ctx context.Context) error {
	err := h.jobs.Delete(ctx, h.name, metav1.DeleteOptions{
		PropagationPolicy: new(metav1.DeletePropagationBackground),
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete render job %s/%s: %w", h.namespace, h.name, err)
	}
	return nil
}

// hasTrueCondition reports whether the Job carries the condition as True.
func hasTrueCondition(job *batchv1.Job, want batchv1.JobConditionType) bool {
	for _, c := range job.Status.Conditions {
		if c.Type == want && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}
