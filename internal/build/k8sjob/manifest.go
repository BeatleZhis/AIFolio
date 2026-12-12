// Package k8sjob runs every render as an isolated Kubernetes Job, so that
// rendering an untrusted document never happens inside the service process.
//
// A build is one pod whose three containers all run the "aifolio" image with
// different arguments:
//
//   - the init container "fetch" downloads the build source from the
//     transfer API into the pod's work volume;
//   - the container "render" turns the source into HTML with Quarto;
//   - the container "upload" publishes the result back to the transfer API.
//
// The transfer containers authenticate with a capability token that is valid
// for exactly one build and is handed in by the worker; the renderer never
// sees it. Nothing else about the pod is variable, so JobManifest is the
// complete audit surface for what a render can do.
package k8sjob

import (
	"errors"
	"fmt"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/BeatleZhis/AIFolio/internal/build"
)

const (
	// executorName is the BUILD_EXECUTOR value that selects this executor.
	executorName = "k8sjob"

	// appLabel and buildLabel are the only labels on the Job and its pods.
	// Deployments select them, e.g. in the NetworkPolicy that confines
	// build pods, so their names are part of the deployment contract.
	appLabel   = "app"
	appValue   = "aifolio-build"
	buildLabel = "build-id"

	// jobPrefix makes render Jobs recognisable and unlikely to collide with
	// anything else in the namespace.
	jobPrefix = "aifolio-"

	// binary is the single executable every container in the pod runs.
	binary = "aifolio"
	// binaryPath is the same executable in the runtime image, which keeps it
	// off PATH: the transfer containers address it absolutely.
	binaryPath = "/aifolio"
	// renderWrapper is the seccomp wrapper of the renderer image: it closes the
	// network for Quarto before handing over to the binary.
	renderWrapper = "offline"

	// The pod's two writable directories. The work volume carries the
	// source and the rendered result between the containers; the tmp
	// volume gives a read-only-root-filesystem container a HOME.
	workVolume = "work"
	workDir    = "/work"
	tmpVolume  = "tmp"
	tmpDir     = "/tmp"

	// minDeadline keeps a tiny render timeout from killing the pod before
	// its containers have even started.
	minDeadline = 60 * time.Second

	// finishedTTL leaves a finished Job around for diagnosis before the TTL
	// controller removes it together with its pods.
	finishedTTL = 3600

	// buildUID is the "nonroot" user (uid and gid 65532) the images run as.
	buildUID = 65532
)

// errNoBuildID rejects the one job value that would alias builds: every
// build with a given id shares one Job name, so an empty id would make
// unrelated builds collide on a single Job.
var errNoBuildID = errors.New("invalid k8sjob job: build id is required")

// Options configures the executor. Values come from the worker's
// configuration; everything is required except the image pull secrets and,
// technically, the service account.
type Options struct {
	Namespace        string
	RendererImage    string
	TransferImage    string
	ServiceAccount   string
	ImagePullSecrets []string
	TransferURL      string
	RenderTimeout    time.Duration
	TotalDeadline    time.Duration
}

// JobManifest returns the Job that runs a build. It is pure: the same
// arguments always yield equal, freshly allocated objects, and only the build
// id, the capability token and the option values find their way into it.
func JobManifest(job build.Job, o Options) (*batchv1.Job, error) {
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("invalid k8sjob options: %w", err)
	}
	if job.BuildID == "" {
		return nil, errNoBuildID
	}

	volumes, err := podVolumes()
	if err != nil {
		return nil, err
	}
	fetch, err := transferContainer("fetch", []string{binaryPath, "transfer", "fetch"}, job, o)
	if err != nil {
		return nil, err
	}
	render, err := renderContainer(o)
	if err != nil {
		return nil, err
	}
	upload, err := transferContainer("upload", []string{binaryPath, "transfer", "upload"}, job, o)
	if err != nil {
		return nil, err
	}
	deadline := activeDeadlineSeconds(o.RenderTimeout, o.TotalDeadline)

	return &batchv1.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName(job.BuildID),
			Namespace: o.Namespace,
			Labels:    labels(job.BuildID),
		},
		Spec: batchv1.JobSpec{
			// A failed render is reported, never retried behind the
			// worker's back.
			BackoffLimit: new(int32(0)),
			// Hard stop for the pod, so a hung render cannot hold its slot.
			ActiveDeadlineSeconds:   &deadline,
			TTLSecondsAfterFinished: new(int32(finishedTTL)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels(job.BuildID)},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever,
					// The pod needs no Kubernetes identity at all: it talks
					// only to the transfer API with its capability token.
					AutomountServiceAccountToken: new(false),
					// Service env vars would only advertise the cluster to
					// the renderer.
					EnableServiceLinks: new(false),
					ServiceAccountName: o.ServiceAccount,
					ImagePullSecrets:   pullSecrets(o.ImagePullSecrets),
					SecurityContext:    podSecurityContext(),
					InitContainers:     []corev1.Container{*fetch},
					Containers:         []corev1.Container{*render, *upload},
					Volumes:            volumes,
				},
			},
		},
	}, nil
}

// validate reports the configuration mistakes that would otherwise surface as
// a rejected Job on the first build.
func (o Options) validate() error {
	var errs []error
	if o.Namespace == "" {
		errs = append(errs, errors.New("namespace is required"))
	}
	if o.RendererImage == "" {
		errs = append(errs, errors.New("renderer image is required"))
	}
	if o.TransferImage == "" {
		errs = append(errs, errors.New("transfer image is required"))
	}
	if o.TransferURL == "" {
		errs = append(errs, errors.New("transfer url is required"))
	}
	if o.RenderTimeout <= 0 {
		errs = append(errs, errors.New("render timeout must be positive"))
	}
	if o.TotalDeadline < o.RenderTimeout {
		errs = append(errs, errors.New("total deadline must be at least the render timeout"))
	}
	return errors.Join(errs...)
}

// jobName returns the name of the Job that runs a build.
func jobName(buildID string) string { return jobPrefix + buildID }

// labels are minted per call so that the Job and its pod template never
// share one map.
func labels(buildID string) map[string]string {
	return map[string]string{appLabel: appValue, buildLabel: buildID}
}

// activeDeadlineSeconds bounds how long the pod may run: the render timeout
// rounded up to whole seconds plus 30s of slack for the transfer containers,
// capped at the worker's total deadline so the Job never outlives the
// worker's interest in it. The result is never below one minute, even when
// the cap is, because a pod killed on startup reports nothing useful.
func activeDeadlineSeconds(renderTimeout, totalDeadline time.Duration) int64 {
	seconds := int64((renderTimeout+time.Second-1)/time.Second) + 30
	if limit := int64(totalDeadline / time.Second); seconds > limit {
		seconds = limit
	}
	if seconds < int64(minDeadline/time.Second) {
		seconds = int64(minDeadline / time.Second)
	}
	return seconds
}

// podSecurityContext is the pod-wide baseline; every container adds its own
// restrictions on top.
func podSecurityContext() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{
		RunAsNonRoot: new(true),
		RunAsUser:    new(int64(buildUID)),
		RunAsGroup:   new(int64(buildUID)),
		// fsGroup makes the shared emptyDir writable for this uid.
		FSGroup: new(int64(buildUID)),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}
}

// containerSecurityContext applies to all three containers.
func containerSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false),
		ReadOnlyRootFilesystem:   new(true),
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
	}
}

// podVolumes returns the only two volumes the pod has. Both are emptyDirs on
// the node with a size cap; the pod has no access to any host path.
func podVolumes() ([]corev1.Volume, error) {
	work, err := quantity("400Mi")
	if err != nil {
		return nil, err
	}
	tmp, err := quantity("112Mi")
	if err != nil {
		return nil, err
	}
	return []corev1.Volume{
		{
			Name: workVolume,
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &work},
			},
		},
		{
			Name: tmpVolume,
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &tmp},
			},
		},
	}, nil
}

// mounts is the volume layout shared by all three containers; a fresh slice
// per container so they do not alias each other.
func mounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{
		{Name: workVolume, MountPath: workDir},
		{Name: tmpVolume, MountPath: tmpDir},
	}
}

// pullSecrets copies the names, so that later edits to the options do not
// reach a manifest that was built earlier.
func pullSecrets(names []string) []corev1.LocalObjectReference {
	if len(names) == 0 {
		return nil
	}
	out := make([]corev1.LocalObjectReference, 0, len(names))
	for _, n := range names {
		out = append(out, corev1.LocalObjectReference{Name: n})
	}
	return out
}

// transferContainer builds the fetch (init) and upload containers. They are
// the same image and command family, differing only in the verb.
func transferContainer(name string, command []string, job build.Job, o Options) (*corev1.Container, error) {
	res, err := resources(
		[]string{"cpu", "10m", "memory", "64Mi"},
		[]string{"cpu", "100m", "memory", "192Mi"},
	)
	if err != nil {
		return nil, err
	}
	return &corev1.Container{
		Name:            name,
		Image:           o.TransferImage,
		Command:         command,
		Env:             transferEnv(job, o),
		Resources:       *res,
		VolumeMounts:    mounts(),
		SecurityContext: containerSecurityContext(),
	}, nil
}

// transferEnv carries the per-build capability to the transfer API. It is
// only ever set on the transfer containers, never on the renderer.
func transferEnv(job build.Job, o Options) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: "BUILD_ID", Value: job.BuildID},
		{Name: "TRANSFER_TOKEN", Value: job.Capability},
		{Name: "TRANSFER_URL", Value: o.TransferURL},
		{Name: "AIFOLIO_WORK", Value: workDir},
	}
}

// renderContainer runs Quarto. HOME is on the tmp volume because the root
// filesystem is read-only.
func renderContainer(o Options) (*corev1.Container, error) {
	res, err := resources(
		[]string{"cpu", "100m", "memory", "256Mi"},
		[]string{"cpu", "1", "memory", "1Gi", "ephemeral-storage", "512Mi"},
	)
	if err != nil {
		return nil, err
	}
	return &corev1.Container{
		Name:    "render",
		Image:   o.RendererImage,
		Command: []string{renderWrapper, binary, "render"},
		Env: []corev1.EnvVar{
			{Name: "HOME", Value: tmpDir},
			{Name: "AIFOLIO_WORK", Value: workDir},
		},
		Resources:       *res,
		VolumeMounts:    mounts(),
		SecurityContext: containerSecurityContext(),
	}, nil
}

// resources builds a requirements block from name/value pairs.
func resources(requests, limits []string) (*corev1.ResourceRequirements, error) {
	req, err := resourceList(requests...)
	if err != nil {
		return nil, err
	}
	lim, err := resourceList(limits...)
	if err != nil {
		return nil, err
	}
	return &corev1.ResourceRequirements{Requests: req, Limits: lim}, nil
}

func resourceList(pairs ...string) (corev1.ResourceList, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("resource list %q: expected name/value pairs", pairs)
	}
	out := make(corev1.ResourceList, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		q, err := quantity(pairs[i+1])
		if err != nil {
			return nil, err
		}
		out[corev1.ResourceName(pairs[i])] = q
	}
	return out, nil
}

// quantity parses a resource quantity. The inputs are constants in this
// file; the error is still checked so that a typo cannot panic a library.
func quantity(s string) (resource.Quantity, error) {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return resource.Quantity{}, fmt.Errorf("resource quantity %q: %w", s, err)
	}
	return q, nil
}
