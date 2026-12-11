package k8sjob

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/build"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

var jobsResource = schema.GroupResource{Group: "batch", Resource: "jobs"}

// newFakeExecutor returns an executor backed by the client-go fake, which
// needs neither a cluster nor a network, plus the fake for assertions.
func newFakeExecutor(t *testing.T, seeds ...runtime.Object) (*Executor, *fake.Clientset) {
	t.Helper()
	cs := fake.NewSimpleClientset(seeds...)
	return &Executor{jobs: cs.BatchV1().Jobs(testOptions.Namespace), opts: testOptions}, cs
}

// seededJob is what a started build looks like in the API.
func seededJob(status batchv1.JobStatus) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: jobName(testBuildID), Namespace: testOptions.Namespace},
		Status:     status,
	}
}

// verbs lists what the executor did against the API, in order.
func verbs(actions []k8stesting.Action) []string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		out = append(out, a.GetVerb())
	}
	return out
}

// assertNoCapability fails if an error text carries the capability token.
func assertNoCapability(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if strings.Contains(err.Error(), testCapability) {
		t.Errorf("error leaks the capability token: %q", err)
	}
}

func TestExecutorName(t *testing.T) {
	if got := new(Executor).Name(); got != "k8sjob" {
		t.Errorf("Name() = %q, want k8sjob", got)
	}
}

func TestStartCreatesTheRenderJob(t *testing.T) {
	e, cs := newFakeExecutor(t)

	h, err := e.Start(t.Context(), testJob)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if h == nil {
		t.Fatal("Start() returned a nil handle")
	}

	stored, err := cs.BatchV1().Jobs(testOptions.Namespace).Get(t.Context(), jobName(testBuildID), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Job was not created in namespace %s: %v", testOptions.Namespace, err)
	}
	want, err := JobManifest(testJob, testOptions)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.Labels, want.Labels) {
		t.Errorf("stored labels = %v, want %v", stored.Labels, want.Labels)
	}
	if !reflect.DeepEqual(stored.Spec, want.Spec) {
		t.Errorf("stored Job spec differs from the manifest")
	}
	if got, want := verbs(cs.Actions()), []string{"create", "get"}; !reflect.DeepEqual(got, want) {
		t.Errorf("API calls = %v, want %v", got, want)
	}
	if got := cs.Actions()[0].GetNamespace(); got != testNamespace {
		t.Errorf("create went to namespace %q, want %q", got, testNamespace)
	}

	res, err := h.Poll(t.Context())
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	if res != (build.Result{State: build.StateRunning}) {
		t.Errorf("Poll() = %+v, want running", res)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	// A Job left behind by an earlier worker process for the same build.
	e, cs := newFakeExecutor(t, seededJob(batchv1.JobStatus{Active: 1}))

	h, err := e.Start(t.Context(), testJob)
	if err != nil {
		t.Fatalf("Start() on an existing Job error = %v", err)
	}
	if h == nil {
		t.Fatal("Start() returned a nil handle for an existing Job")
	}

	res, err := h.Poll(t.Context())
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	if res != (build.Result{State: build.StateRunning}) {
		t.Errorf("Poll() = %+v, want running", res)
	}

	// The existing Job is adopted, not replaced: still one pod in flight.
	stored, err := cs.BatchV1().Jobs(testOptions.Namespace).Get(t.Context(), jobName(testBuildID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status.Active != 1 {
		t.Errorf("existing Job was replaced: %+v", stored.Status)
	}
	if got, want := verbs(cs.Actions()), []string{"create", "get", "get"}; !reflect.DeepEqual(got, want) {
		t.Errorf("API calls = %v, want %v (nothing else is created or replaced)", got, want)
	}
}

func TestStartTreatsAlreadyExistsAsSuccess(t *testing.T) {
	e, cs := newFakeExecutor(t)
	// The API server's answer to a duplicate create (HTTP 409) must not turn
	// into a build failure, whatever is in storage at the time.
	cs.PrependReactor("create", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewAlreadyExists(jobsResource, jobName(testBuildID))
	})
	h, err := e.Start(t.Context(), testJob)
	if err != nil || h == nil {
		t.Fatalf("Start() = (%v, %v), want a handle and no error for AlreadyExists", h, err)
	}
}

func TestStartRejectsInvalidInputBeforeTouchingTheAPI(t *testing.T) {
	e, cs := newFakeExecutor(t)

	e.opts = Options{}
	h, err := e.Start(t.Context(), testJob)
	if err == nil || h != nil {
		t.Fatalf("Start() with no options = (%v, %v), want an error", h, err)
	}

	e.opts = testOptions
	h, err = e.Start(t.Context(), build.Job{Capability: testCapability})
	if err == nil || h != nil {
		t.Fatalf("Start() without a build id = (%v, %v), want an error", h, err)
	}
	assertNoCapability(t, err)

	if actions := cs.Actions(); len(actions) != 0 {
		t.Errorf("API calls = %v, want none", actions)
	}
}

func TestStartReturnsAPIServerErrors(t *testing.T) {
	e, cs := newFakeExecutor(t)
	cs.PrependReactor("create", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(jobsResource, jobName(testBuildID), errors.New("jobs are not allowed"))
	})

	h, err := e.Start(t.Context(), testJob)
	if err == nil || h != nil {
		t.Fatalf("Start() = (%v, %v), want an error and no handle", h, err)
	}
	if !apierrors.IsForbidden(err) {
		t.Errorf("error %v does not wrap the API error", err)
	}
	if !strings.Contains(err.Error(), jobName(testBuildID)) {
		t.Errorf("error %q does not name the Job", err)
	}
	assertNoCapability(t, err)
}

func TestPoll(t *testing.T) {
	failed := build.Result{State: build.StateFailed, Err: "render Job failed"}
	deadline := seededJob(batchv1.JobStatus{
		Active: 1,
		Conditions: []batchv1.JobCondition{{
			Type:   batchv1.JobFailed,
			Status: corev1.ConditionTrue,
			Reason: "DeadlineExceeded",
		}},
	})
	cases := []struct {
		name string
		job  runtime.Object // nil: the Job is gone
		want build.Result
	}{
		{"just created", seededJob(batchv1.JobStatus{}), build.Result{State: build.StateRunning}},
		{"running", seededJob(batchv1.JobStatus{Active: 1}), build.Result{State: build.StateRunning}},
		{"succeeded", seededJob(batchv1.JobStatus{Succeeded: 1}), build.Result{State: build.StateSucceeded}},
		{"failed", seededJob(batchv1.JobStatus{Failed: 1}), failed},
		{"failure outranks success", seededJob(batchv1.JobStatus{Succeeded: 1, Failed: 1}), failed},
		{"deadline exceeded before the pod was counted", deadline, failed},
		{"condition that is not true yet", seededJob(batchv1.JobStatus{
			Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionFalse}},
		}), build.Result{State: build.StateRunning}},
		{"gone", nil, build.Result{State: build.StateFailed, Err: "render Job disappeared"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seeds []runtime.Object
			if tc.job != nil {
				seeds = append(seeds, tc.job)
			}
			e, _ := newFakeExecutor(t, seeds...)
			h, err := e.Attach(testJob)
			if err != nil {
				t.Fatal(err)
			}
			got, err := h.Poll(t.Context())
			if err != nil {
				t.Fatalf("Poll() error = %v", err)
			}
			if got != tc.want {
				t.Errorf("Poll() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPollReturnsAPIServerErrors(t *testing.T) {
	e, cs := newFakeExecutor(t, seededJob(batchv1.JobStatus{}))
	cs.PrependReactor("get", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInternalError(errors.New("etcd is unreachable"))
	})
	h, err := e.Attach(testJob)
	if err != nil {
		t.Fatal(err)
	}

	res, err := h.Poll(t.Context())
	if err == nil {
		t.Fatalf("Poll() = %+v, want an error", res)
	}
	if !apierrors.IsInternalError(err) {
		t.Errorf("error %v does not wrap the API error", err)
	}
	if res != (build.Result{}) {
		t.Errorf("Poll() result = %+v alongside an error, want the zero value", res)
	}
}

func TestStopDeletesTheJobInBackground(t *testing.T) {
	e, cs := newFakeExecutor(t, seededJob(batchv1.JobStatus{Active: 1}))
	h, err := e.Attach(testJob)
	if err != nil {
		t.Fatal(err)
	}

	if err := h.Stop(t.Context()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	_, err = cs.BatchV1().Jobs(testOptions.Namespace).Get(t.Context(), jobName(testBuildID), metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("Job still exists after Stop(): %v", err)
	}
	// Stopping something that is already gone is not an error.
	if err := h.Stop(t.Context()); err != nil {
		t.Errorf("second Stop() error = %v", err)
	}

	if got, want := verbs(cs.Actions()), []string{"delete", "get", "delete"}; !reflect.DeepEqual(got, want) {
		t.Errorf("API calls = %v, want %v", got, want)
	}
	deletes := 0
	for _, a := range cs.Actions() {
		del, ok := a.(k8stesting.DeleteAction)
		if !ok {
			continue
		}
		deletes++
		if del.GetName() != jobName(testBuildID) {
			t.Errorf("deleted %q, want %q", del.GetName(), jobName(testBuildID))
		}
		if policy := del.GetDeleteOptions().PropagationPolicy; policy == nil || *policy != metav1.DeletePropagationBackground {
			t.Errorf("propagation policy = %v, want Background", policy)
		}
	}
	if deletes != 2 {
		t.Errorf("%d deletes, want 2", deletes)
	}
}

func TestStopReturnsAPIServerErrors(t *testing.T) {
	e, cs := newFakeExecutor(t, seededJob(batchv1.JobStatus{Active: 1}))
	cs.PrependReactor("delete", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(jobsResource, jobName(testBuildID), errors.New("jobs are not allowed"))
	})
	h, err := e.Attach(testJob)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(t.Context()); !apierrors.IsForbidden(err) {
		t.Errorf("Stop() error = %v, want the wrapped API error", err)
	}
}

func TestAttach(t *testing.T) {
	t.Run("to a running job", func(t *testing.T) {
		e, cs := newFakeExecutor(t, seededJob(batchv1.JobStatus{Active: 1}))
		h, err := e.Attach(testJob)
		if err != nil {
			t.Fatalf("Attach() error = %v", err)
		}
		if h == nil {
			t.Fatal("Attach() returned a nil handle")
		}
		if actions := cs.Actions(); len(actions) != 0 {
			t.Fatalf("Attach() talked to the API: %v", actions)
		}
		res, err := h.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if res != (build.Result{State: build.StateRunning}) {
			t.Errorf("Poll() = %+v, want running", res)
		}
	})

	t.Run("to a job that is gone", func(t *testing.T) {
		e, cs := newFakeExecutor(t)
		h, err := e.Attach(testJob)
		if err != nil {
			t.Fatalf("Attach() error = %v", err)
		}
		res, err := h.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := build.Result{State: build.StateFailed, Err: "render Job disappeared"}
		if res != want {
			t.Errorf("Poll() = %+v, want %+v", res, want)
		}
		// Nothing was created on the way.
		for _, a := range cs.Actions() {
			if a.GetVerb() != "get" {
				t.Errorf("unexpected API call %T %+v", a, a)
			}
		}
	})

	t.Run("without a build id", func(t *testing.T) {
		e, _ := newFakeExecutor(t)
		if h, err := e.Attach(build.Job{}); err == nil || h != nil {
			t.Errorf("Attach() without a build id = (%v, %v), want an error", h, err)
		}
	})
}

func TestUninitialisedExecutor(t *testing.T) {
	var nilExecutor *Executor
	if _, err := nilExecutor.Start(t.Context(), testJob); err == nil {
		t.Error("Start() on a nil executor did not fail")
	}
	if _, err := nilExecutor.Attach(testJob); err == nil {
		t.Error("Attach() on a nil executor did not fail")
	}
	if _, err := new(Executor).Start(t.Context(), testJob); err == nil {
		t.Error("Start() on a zero executor did not fail")
	}
}

func TestNewExecutorRejectsInvalidOptions(t *testing.T) {
	e, err := NewExecutor(Options{})
	if err == nil || e != nil {
		t.Fatalf("NewExecutor() = (%v, %v), want an error", e, err)
	}
	if !strings.Contains(err.Error(), "namespace is required") {
		t.Errorf("error %q does not explain what is missing", err)
	}
}

// outsideCluster makes sure the in-cluster path cannot be taken.
func outsideCluster(t *testing.T) {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
}

func writeKubeconfig(t *testing.T) string {
	t.Helper()
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["scratch"] = &clientcmdapi.Cluster{Server: "https://127.0.0.1:6443", InsecureSkipTLSVerify: true}
	cfg.AuthInfos["scratch"] = &clientcmdapi.AuthInfo{Token: "scratch-token"}
	cfg.Contexts["scratch"] = &clientcmdapi.Context{Cluster: "scratch", AuthInfo: "scratch"}
	cfg.CurrentContext = "scratch"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*cfg, path); err != nil {
		t.Fatalf("writing kubeconfig: %v", err)
	}
	return path
}

func TestNewExecutorFallsBackToTheKubeconfig(t *testing.T) {
	outsideCluster(t)
	t.Setenv(clientcmd.RecommendedConfigPathEnvVar, writeKubeconfig(t))

	e, err := NewExecutor(testOptions)
	if err != nil {
		t.Fatalf("NewExecutor() error = %v", err)
	}
	if e.Name() != "k8sjob" {
		t.Errorf("Name() = %q, want k8sjob", e.Name())
	}
	if e.jobs == nil {
		t.Error("NewExecutor() returned an executor without a Jobs client")
	}
	if !reflect.DeepEqual(e.opts, testOptions) {
		t.Errorf("options = %+v, want %+v", e.opts, testOptions)
	}
}

func TestNewExecutorFailsWithoutClusterOrKubeconfig(t *testing.T) {
	outsideCluster(t)
	t.Setenv(clientcmd.RecommendedConfigPathEnvVar, filepath.Join(t.TempDir(), "missing"))

	if e, err := NewExecutor(testOptions); err == nil || e != nil {
		t.Errorf("NewExecutor() = (%v, %v), want an error", e, err)
	}
}
