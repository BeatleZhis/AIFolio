package k8sjob

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/build"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	testNamespace  = "aifolio"
	testBuildID    = "0f1e2d3c-4b5a-4678-8796-a5b4c3d2e1f0"
	testCapability = "capability-7f3a9c1e"
)

var testJob = build.Job{BuildID: testBuildID, Capability: testCapability}

var testOptions = Options{
	Namespace:        testNamespace,
	RendererImage:    "registry.example/aifolio-quarto@sha256:1111",
	TransferImage:    "registry.example/aifolio@sha256:2222",
	ServiceAccount:   "aifolio-build",
	ImagePullSecrets: []string{"pull-a", "pull-b"},
	TransferURL:      "http://aifolio.aifolio.svc.cluster.local:8080/internal/transfer",
	RenderTimeout:    120 * time.Second,
	TotalDeadline:    600 * time.Second,
}

func wantPodSecurity() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{
		RunAsNonRoot: new(true),
		RunAsUser:    new(int64(65532)),
		RunAsGroup:   new(int64(65532)),
		FSGroup:      new(int64(65532)),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}
}

func wantContainerSecurity() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false),
		ReadOnlyRootFilesystem:   new(true),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
}

func wantMounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{
		{Name: "work", MountPath: "/work"},
		{Name: "tmp", MountPath: "/tmp"},
	}
}

// quantities renders a resource list for comparison.
func quantities(l corev1.ResourceList) map[string]string {
	out := make(map[string]string, len(l))
	for name, q := range l {
		out[string(name)] = q.String()
	}
	return out
}

// checkContainer compares everything but the resources field by field, so
// that any extra or missing setting shows up.
func checkContainer(t *testing.T, got, want corev1.Container, requests, limits map[string]string) {
	t.Helper()
	res := got.Resources
	got.Resources = corev1.ResourceRequirements{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("container %s\n got %+v\nwant %+v", want.Name, got, want)
	}
	if q := quantities(res.Requests); !reflect.DeepEqual(q, requests) {
		t.Errorf("container %s requests = %v, want %v", want.Name, q, requests)
	}
	if q := quantities(res.Limits); !reflect.DeepEqual(q, limits) {
		t.Errorf("container %s limits = %v, want %v", want.Name, q, limits)
	}
}

func TestJobManifest(t *testing.T) {
	job, err := JobManifest(testJob, testOptions)
	if err != nil {
		t.Fatalf("JobManifest() error = %v", err)
	}
	pod := job.Spec.Template

	t.Run("object meta", func(t *testing.T) {
		if job.APIVersion != "batch/v1" || job.Kind != "Job" {
			t.Errorf("TypeMeta = %s, %s; want batch/v1, Job", job.APIVersion, job.Kind)
		}
		if job.Name != "aifolio-"+testBuildID {
			t.Errorf("Name = %q, want aifolio-%s", job.Name, testBuildID)
		}
		if job.Namespace != testNamespace {
			t.Errorf("Namespace = %q, want %q", job.Namespace, testNamespace)
		}
	})

	t.Run("labels on the job and its pod", func(t *testing.T) {
		want := map[string]string{"app": "aifolio-build", "build-id": testBuildID}
		if !reflect.DeepEqual(job.Labels, want) {
			t.Errorf("Job labels = %v, want %v", job.Labels, want)
		}
		if !reflect.DeepEqual(pod.Labels, want) {
			t.Errorf("pod labels = %v, want %v", pod.Labels, want)
		}
	})

	t.Run("job spec", func(t *testing.T) {
		if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
			t.Errorf("backoffLimit = %v, want 0", job.Spec.BackoffLimit)
		}
		if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != 150 {
			t.Errorf("activeDeadlineSeconds = %d, want 150 (120s render + 30s)", ptrVal(job.Spec.ActiveDeadlineSeconds))
		}
		if job.Spec.TTLSecondsAfterFinished == nil || *job.Spec.TTLSecondsAfterFinished != 3600 {
			t.Errorf("ttlSecondsAfterFinished = %d, want 3600", ptrVal(job.Spec.TTLSecondsAfterFinished))
		}
	})

	t.Run("pod spec", func(t *testing.T) {
		spec := pod.Spec
		if spec.RestartPolicy != corev1.RestartPolicyNever {
			t.Errorf("restartPolicy = %q, want Never", spec.RestartPolicy)
		}
		if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
			t.Errorf("automountServiceAccountToken = %v, want false", spec.AutomountServiceAccountToken)
		}
		if spec.EnableServiceLinks == nil || *spec.EnableServiceLinks {
			t.Errorf("enableServiceLinks = %v, want false", spec.EnableServiceLinks)
		}
		if spec.ServiceAccountName != "aifolio-build" {
			t.Errorf("serviceAccountName = %q, want aifolio-build", spec.ServiceAccountName)
		}
		wantSecrets := []corev1.LocalObjectReference{{Name: "pull-a"}, {Name: "pull-b"}}
		if !reflect.DeepEqual(spec.ImagePullSecrets, wantSecrets) {
			t.Errorf("imagePullSecrets = %v, want %v", spec.ImagePullSecrets, wantSecrets)
		}
		if !reflect.DeepEqual(spec.SecurityContext, wantPodSecurity()) {
			t.Errorf("pod securityContext = %+v", spec.SecurityContext)
		}
		if spec.HostNetwork || spec.HostPID || spec.HostIPC {
			t.Errorf("pod shares host namespaces: network=%v pid=%v ipc=%v",
				spec.HostNetwork, spec.HostPID, spec.HostIPC)
		}
		if n := len(spec.InitContainers); n != 1 {
			t.Fatalf("got %d init containers, want 1 (fetch)", n)
		}
		if n := len(spec.Containers); n != 2 {
			t.Fatalf("got %d containers, want 2 (render, upload)", n)
		}
	})

	t.Run("volumes", func(t *testing.T) {
		spec := pod.Spec
		wantSizes := map[string]string{"work": "400Mi", "tmp": "112Mi"}
		if len(spec.Volumes) != len(wantSizes) {
			t.Fatalf("got %d volumes (%v), want %d", len(spec.Volumes), spec.Volumes, len(wantSizes))
		}
		for _, v := range spec.Volumes {
			size, ok := wantSizes[v.Name]
			if !ok {
				t.Errorf("unexpected volume %q", v.Name)
				continue
			}
			if v.HostPath != nil {
				t.Errorf("volume %s mounts a host path", v.Name)
			}
			if v.EmptyDir == nil {
				t.Errorf("volume %s is not an emptyDir: %+v", v.Name, v.VolumeSource)
				continue
			}
			if v.EmptyDir.SizeLimit == nil || v.EmptyDir.SizeLimit.String() != size {
				t.Errorf("volume %s sizeLimit = %v, want %s", v.Name, v.EmptyDir.SizeLimit, size)
			}
		}
		// No host path may hide anywhere in the pod, including under fields
		// that did not exist when this test was written.
		wire, err := json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(wire), "hostPath") {
			t.Error("pod spec references a hostPath")
		}
	})

	t.Run("init container fetch", func(t *testing.T) {
		checkContainer(t, pod.Spec.InitContainers[0], corev1.Container{
			Name:    "fetch",
			Image:   testOptions.TransferImage,
			Command: []string{"/aifolio", "transfer", "fetch"},
			Env: []corev1.EnvVar{
				{Name: "BUILD_ID", Value: testBuildID},
				{Name: "TRANSFER_TOKEN", Value: testCapability},
				{Name: "TRANSFER_URL", Value: testOptions.TransferURL},
				{Name: "AIFOLIO_WORK", Value: "/work"},
			},
			VolumeMounts:    wantMounts(),
			SecurityContext: wantContainerSecurity(),
		}, map[string]string{"cpu": "10m", "memory": "64Mi"},
			map[string]string{"cpu": "100m", "memory": "192Mi"})
	})

	t.Run("container render", func(t *testing.T) {
		checkContainer(t, pod.Spec.Containers[0], corev1.Container{
			Name:    "render",
			Image:   testOptions.RendererImage,
			Command: []string{"offline", "aifolio", "render"},
			Env: []corev1.EnvVar{
				{Name: "HOME", Value: "/tmp"},
				{Name: "AIFOLIO_WORK", Value: "/work"},
			},
			VolumeMounts:    wantMounts(),
			SecurityContext: wantContainerSecurity(),
		}, map[string]string{"cpu": "100m", "memory": "256Mi"},
			map[string]string{"cpu": "1", "memory": "1Gi", "ephemeral-storage": "512Mi"})
	})

	t.Run("container upload", func(t *testing.T) {
		checkContainer(t, pod.Spec.Containers[1], corev1.Container{
			Name:    "upload",
			Image:   testOptions.TransferImage,
			Command: []string{"/aifolio", "transfer", "upload"},
			Env: []corev1.EnvVar{
				{Name: "BUILD_ID", Value: testBuildID},
				{Name: "TRANSFER_TOKEN", Value: testCapability},
				{Name: "TRANSFER_URL", Value: testOptions.TransferURL},
				{Name: "AIFOLIO_WORK", Value: "/work"},
			},
			VolumeMounts:    wantMounts(),
			SecurityContext: wantContainerSecurity(),
		}, map[string]string{"cpu": "10m", "memory": "64Mi"},
			map[string]string{"cpu": "100m", "memory": "192Mi"})
	})

	t.Run("renderer never sees the capability", func(t *testing.T) {
		for _, c := range pod.Spec.Containers {
			if c.Name != "render" {
				continue
			}
			for _, v := range c.Env {
				if v.Value == testCapability {
					t.Errorf("render container carries the capability as %s", v.Name)
				}
			}
		}
	})
}

func ptrVal[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func TestJobManifestActiveDeadline(t *testing.T) {
	cases := []struct {
		name          string
		renderTimeout time.Duration
		totalDeadline time.Duration
		want          int64
	}{
		{"render timeout plus 30s", 120 * time.Second, 600 * time.Second, 150},
		{"render timeout is rounded up", 30501 * time.Millisecond, 600 * time.Second, 61},
		{"capped at the total deadline", 100 * time.Second, 110 * time.Second, 110},
		{"cap ignores fractional seconds", 40 * time.Second, 65900 * time.Millisecond, 65},
		{"cap below one minute is floored", 40 * time.Second, 45900 * time.Millisecond, 60},
		{"cap equal to the render timeout", 120 * time.Second, 120 * time.Second, 120},
		{"at least 60s", 1500 * time.Millisecond, 600 * time.Second, 60},
		{"the 60s floor outranks a lower cap", 5 * time.Second, 10 * time.Second, 60},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := testOptions
			o.RenderTimeout, o.TotalDeadline = tc.renderTimeout, tc.totalDeadline
			job, err := JobManifest(testJob, o)
			if err != nil {
				t.Fatalf("JobManifest() error = %v", err)
			}
			if got := ptrVal(job.Spec.ActiveDeadlineSeconds); got != tc.want {
				t.Errorf("activeDeadlineSeconds = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestJobManifestValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Options)
		want   string
	}{
		{"empty namespace", func(o *Options) { o.Namespace = "" }, "namespace is required"},
		{"empty renderer image", func(o *Options) { o.RendererImage = "" }, "renderer image is required"},
		{"empty transfer image", func(o *Options) { o.TransferImage = "" }, "transfer image is required"},
		{"empty transfer url", func(o *Options) { o.TransferURL = "" }, "transfer url is required"},
		{"zero render timeout", func(o *Options) { o.RenderTimeout = 0 }, "render timeout must be positive"},
		{"negative render timeout", func(o *Options) { o.RenderTimeout = -time.Second }, "render timeout must be positive"},
		{"total deadline below render timeout", func(o *Options) { o.TotalDeadline = testOptions.RenderTimeout - time.Second },
			"total deadline must be at least the render timeout"},
		{"zero total deadline", func(o *Options) { o.TotalDeadline = 0 }, "total deadline must be at least the render timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := testOptions
			tc.mutate(&o)
			job, err := JobManifest(testJob, o)
			if err == nil || job != nil {
				t.Fatalf("JobManifest() = (%v, %v), want an error and no Job", job, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
			// A rejected build must not leak its capability in the error.
			if strings.Contains(err.Error(), testCapability) {
				t.Errorf("error leaks the capability token: %q", err)
			}
		})
	}

	t.Run("empty build id", func(t *testing.T) {
		job, err := JobManifest(build.Job{Capability: testCapability}, testOptions)
		if err == nil || job != nil {
			t.Fatalf("JobManifest() = (%v, %v), want an error and no Job", job, err)
		}
		if !errors.Is(err, errNoBuildID) {
			t.Errorf("error = %v, want errNoBuildID", err)
		}
	})

	t.Run("all mistakes are reported at once", func(t *testing.T) {
		_, err := JobManifest(testJob, Options{})
		for _, want := range []string{"namespace", "renderer image", "transfer image", "transfer url", "render timeout"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error %v does not mention %q", err, want)
			}
		}
	})

	t.Run("total deadline equal to the render timeout is valid", func(t *testing.T) {
		o := testOptions
		o.TotalDeadline = o.RenderTimeout
		if _, err := JobManifest(testJob, o); err != nil {
			t.Errorf("JobManifest() error = %v", err)
		}
	})
}

func TestJobManifestReturnsIndependentObjects(t *testing.T) {
	first, err := JobManifest(testJob, testOptions)
	if err != nil {
		t.Fatal(err)
	}
	second, err := JobManifest(testJob, testOptions)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("two manifests for the same build differ")
	}

	// Mutating one manifest, or the options it was built from, must not
	// reach any other.
	snapshot := second.DeepCopy()
	before := wire(t, second)
	first.Labels["build-id"] = "tampered"
	first.Spec.Template.Labels["app"] = "tampered"
	first.Spec.Template.Spec.Containers[1].Env[1].Value = "tampered"
	*first.Spec.Template.Spec.Volumes[0].EmptyDir.SizeLimit = resource.MustParse("1Gi")
	first.Spec.Template.Spec.ImagePullSecrets[0].Name = "tampered"
	testOptions.ImagePullSecrets[0] = "tampered"

	if got := wire(t, second); got != before {
		t.Error("mutating one manifest changed another")
	}
	third, err := JobManifest(testJob, testOptions)
	if err != nil {
		t.Fatal(err)
	}
	// The new manifest differs only by the pull secret it read from the
	// options as they are now.
	snapshot.Spec.Template.Spec.ImagePullSecrets[0].Name = "tampered"
	if got, want := wire(t, third), wire(t, snapshot); got != want {
		t.Errorf("a fresh manifest carries state from an earlier one:\n got %s\nwant %s", got, want)
	}
	testOptions.ImagePullSecrets[0] = "pull-a"
}

// wire renders a Job the way the API server would see it.
func wire(t *testing.T, job *batchv1.Job) string {
	t.Helper()
	b, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestJobManifestWithoutPullSecrets(t *testing.T) {
	o := testOptions
	o.ImagePullSecrets = nil
	job, err := JobManifest(testJob, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := job.Spec.Template.Spec.ImagePullSecrets; got != nil {
		t.Errorf("imagePullSecrets = %v, want none", got)
	}
}

func TestResourceListRejectsBadInput(t *testing.T) {
	for _, pairs := range [][]string{{"cpu"}, {"cpu", "lots"}, {"memory", "1", "cpu"}} {
		if _, err := resourceList(pairs...); err == nil {
			t.Errorf("resourceList(%q) succeeded, want an error", pairs)
		}
	}
}
