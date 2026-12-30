// Package k8s provides prepared Kubernetes Job lifecycle primitives.
//
// Execution policy such as image resolution and agent argument construction,
// and the record of the steps that run, belong to
// internal/k8sruntime/pipeline.Runtime. Launcher only makes API calls: it
// creates, reads and deletes Jobs and remembers none.
package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
)

// Config is the Kubernetes Job primitive configuration.
type Config struct {
	// AgentImage: image containing the piper CLI binary (used as initContainer)
	AgentImage string

	// AgentImagePullPolicy: image pull policy for the agent initContainer
	// (runtime.k8s.image_pull_policy; the composition root sets its default).
	AgentImagePullPolicy string

	// TTLAfterFinished: seconds after which a finished Job is automatically deleted. nil means no auto-deletion.
	TTLAfterFinished *int32

	// PodTemplate is the server's default: a step's own is merged onto it.
	PodTemplate corev1.PodTemplateSpec
}

// StepContainer is the container of a step's pod that runs the agent.
const StepContainer = "step"

const (
	// agentBinarySrc is the path of the piper CLI binary inside the agent image.
	agentBinarySrc = "/piper"
	// agentBinaryDst is where the binary is copied to in the shared emptyDir volume.
	agentBinaryDst = "/piper-tools/piper"
	// agentSubcmd and agentExecSubcmd are the piper CLI subcommands for step execution.
	agentSubcmd     = "agent"
	agentExecSubcmd = "exec"
	taskSecretKey   = "task.json"
	taskMountPath   = "/piper-task"
)

// Launcher owns Kubernetes API operations for prepared Jobs.
type Launcher struct {
	cfg       Config
	clientset kubernetes.Interface
}

// NewWithClient creates a Launcher that talks to the cluster through clientset.
func NewWithClient(cfg Config, clientset kubernetes.Interface) *Launcher {
	return &Launcher{cfg: cfg, clientset: clientset}
}

// StepDirs are the step container's input and output roots, each an
// emptyDir mounted at that path (ExecSpec.InputDir/OutputDir).
type StepDirs struct {
	Input  string
	Output string
}

// CreateJob creates a Job in namespace from execution inputs already resolved
// by the runtime.
func (l *Launcher) CreateJob(ctx context.Context, namespace string, task *proto.Task, runtimeKey, image string, dirs StepDirs, agentArgs, env []string) (string, error) {
	if task == nil {
		return "", fmt.Errorf("task is required")
	}
	if image == "" {
		return "", fmt.Errorf("container image is required")
	}
	job, err := l.buildJob(namespace, task, image, dirs, agentArgs, env)
	if err != nil {
		return "", err
	}
	if runtimeKey != "" {
		job.Name = k8smanifest.SafeName(runtimeKey)
	}
	taskSecret, err := l.createTaskSecret(ctx, namespace, job.Name, task)
	if err != nil {
		return "", err
	}
	addTaskSecretVolume(&job.Spec.Template, taskSecret.Name)

	created, err := l.clientset.BatchV1().Jobs(namespace).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		_ = l.clientset.CoreV1().Secrets(namespace).Delete(ctx, taskSecret.Name, metav1.DeleteOptions{})
		return "", fmt.Errorf("create job %s: %w", job.Name, err)
	}
	if err := l.attachTaskSecretOwner(ctx, namespace, taskSecret.Name, created); err != nil {
		_ = l.deleteJobAndDependents(ctx, namespace, created.Name)
		return "", fmt.Errorf("attach task secret owner reference for job %s: %w", created.Name, err)
	}
	return job.Name, nil
}

// DeleteJob deletes one Job.
func (l *Launcher) DeleteJob(ctx context.Context, namespace, name string) error {
	if name == "" {
		return fmt.Errorf("job name is required")
	}
	return l.deleteJobAndDependents(ctx, namespace, name)
}

// jobDeleteOptions must be used for every Job delete. The API server's
// default GC policy for batch/v1 Jobs is OrphanDependents (kept for
// backwards compatibility), so a delete with an empty DeleteOptions leaves
// the Job's Pods running and strips their ownerReferences — which is exactly
// the "Running Pod with no ownerReferences" a live QA pass found after
// Cancel run. kubectl hides this because it sends --cascade=background.
func jobDeleteOptions() metav1.DeleteOptions {
	policy := metav1.DeletePropagationBackground
	return metav1.DeleteOptions{PropagationPolicy: &policy}
}

// deleteJobAndDependents deletes a Job with background propagation (its Pods
// go with it) and its task Secret. The Secret is normally GC'd through its
// Job ownerReference; deleting it here covers CreateJob's rollback, where
// attaching that ownerReference is what failed.
func (l *Launcher) deleteJobAndDependents(ctx context.Context, namespace, name string) error {
	if err := l.clientset.BatchV1().Jobs(namespace).Delete(ctx, name, jobDeleteOptions()); err != nil {
		return err
	}
	_ = l.clientset.CoreV1().Secrets(namespace).Delete(ctx, taskSecretName(name), metav1.DeleteOptions{})
	return nil
}

// Jobs lists the piper Jobs of namespace by name.
func (l *Launcher) Jobs(ctx context.Context, namespace string) (map[string]batchv1.Job, error) {
	list, err := l.clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: k8smanifest.ManagedSelector(),
	})
	if err != nil {
		return nil, err
	}
	jobs := make(map[string]batchv1.Job, len(list.Items))
	for _, job := range list.Items {
		jobs[job.Name] = job
	}
	return jobs, nil
}

// JobEnded reports whether the Job succeeded or failed.
func JobEnded(job batchv1.Job) bool { return jobSucceeded(job) || jobFailed(job) }

// JobResult reads the result of an ended Job from its pod's termination
// message. Without a valid one the result is nil and failure says why. An
// error means that the API did not answer.
func (l *Launcher) JobResult(ctx context.Context, job batchv1.Job) (result *proto.TaskResult, failure string, err error) {
	pods, err := l.clientset.CoreV1().Pods(job.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + job.Name,
	})
	if err != nil {
		return nil, "", err
	}
	if result := terminationResult(job.Name, pods.Items); result != nil {
		return result, "", nil
	}
	if jobFailed(job) {
		return nil, k8sJobFailureMessage(job), nil
	}
	// Job succeeded but no valid termination log — infra issue.
	return nil, "termination_result_invalid: missing or unreadable result", nil
}

// terminationResult parses the AgentResult in the termination message of the
// most recently created pod. Nil when it is missing or invalid.
func terminationResult(jobName string, pods []corev1.Pod) *proto.TaskResult {
	if len(pods) == 0 {
		return nil
	}
	pod := pods[0]
	for _, p := range pods[1:] {
		if p.CreationTimestamp.After(pod.CreationTimestamp.Time) {
			pod = p
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Terminated == nil || cs.State.Terminated.Message == "" {
			continue
		}
		result, err := agent.ReadAgentResult([]byte(cs.State.Terminated.Message))
		if err != nil {
			slog.Warn("k8s: termination message parse failed", "job", jobName, "err", err)
			return nil
		}
		return &result
	}
	return nil
}

func jobSucceeded(job batchv1.Job) bool {
	if job.Status.Succeeded > 0 {
		return true
	}
	for _, cond := range job.Status.Conditions {
		if cond.Type == batchv1.JobComplete && cond.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

func jobFailed(job batchv1.Job) bool {
	if job.Status.Failed > 0 {
		return true
	}
	for _, cond := range job.Status.Conditions {
		if cond.Type == batchv1.JobFailed && cond.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

func k8sJobFailureMessage(job batchv1.Job) string {
	for _, cond := range job.Status.Conditions {
		if cond.Type == batchv1.JobFailed && cond.Message != "" {
			return cond.Message
		}
		if cond.Type == batchv1.JobFailed && cond.Reason != "" {
			return cond.Reason
		}
	}
	return "k8s job failed"
}

// CancelRun deletes all piper Jobs of a run in namespace.
func (l *Launcher) CancelRun(ctx context.Context, namespace, runID string) error {
	selector := k8smanifest.LabelRunID + "=" + k8smanifest.LabelValue(runID)
	jobs, err := l.clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, job := range jobs.Items {
		if err := l.deleteJobAndDependents(ctx, namespace, job.Name); err != nil {
			errs = append(errs, fmt.Errorf("delete job %s: %w", job.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (l *Launcher) createTaskSecret(ctx context.Context, namespace, jobName string, task *proto.Task) (*corev1.Secret, error) {
	data, err := json.Marshal(task)
	if err != nil {
		return nil, fmt.Errorf("marshal task secret: %w", err)
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      taskSecretName(jobName),
			Namespace: namespace,
			Labels:    l.jobLabels(task),
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{taskSecretKey: data},
	}
	created, err := l.clientset.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("create task secret %s: %w", secret.Name, err)
	}
	return created, nil
}

func (l *Launcher) attachTaskSecretOwner(ctx context.Context, namespace, secretName string, job *batchv1.Job) error {
	secret, err := l.clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	secret.OwnerReferences = append(secret.OwnerReferences, metav1.OwnerReference{
		APIVersion: batchv1.SchemeGroupVersion.String(),
		Kind:       "Job",
		Name:       job.Name,
		UID:        job.UID,
	})
	_, err = l.clientset.CoreV1().Secrets(namespace).Update(ctx, secret, metav1.UpdateOptions{})
	return err
}

func addTaskSecretVolume(tpl *corev1.PodTemplateSpec, secretName string) {
	tpl.Spec.Volumes = append(tpl.Spec.Volumes, corev1.Volume{
		Name: "piper-task",
		// 0444: the agent runs as whatever user the step image declares
		// (jupyter images are UID 1000), and secret files are root-owned. The
		// Secret is mounted only into this pod's step container, so world-read
		// does not widen who can see it.
		VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName:  secretName,
			DefaultMode: ptrInt32(0444),
		}},
	})
	c := k8smanifest.NamedContainer(tpl, StepContainer)
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{
		Name:      "piper-task",
		MountPath: taskMountPath,
		ReadOnly:  true,
	})
}

func ptrInt32(v int32) *int32 {
	return &v
}

func taskSecretName(jobName string) string {
	return k8smanifest.SafeName(jobName + "-task")
}

func (l *Launcher) jobLabels(task *proto.Task) map[string]string {
	return map[string]string{
		k8smanifest.LabelManagedBy: k8smanifest.ManagedByPiper,
		k8smanifest.LabelRunID:     k8smanifest.LabelValue(task.RunID),
		k8smanifest.LabelStepName:  k8smanifest.LabelValue(task.StepName),
	}
}

func (l *Launcher) buildJob(namespace string, task *proto.Task, image string, dirs StepDirs, agentArgs []string, extraEnv ...[]string) (*batchv1.Job, error) {
	backoffLimit := int32(0) // piper queue manages retries
	var ttl *int32
	if l.cfg.TTLAfterFinished != nil && *l.cfg.TTLAfterFinished > 0 {
		ttl = l.cfg.TTLAfterFinished
	}
	step := decodeTaskStep(task)
	podTemplate, err := l.buildStepPodTemplate(step, image, dirs, agentArgs, extraEnv...)
	if err != nil {
		return nil, err
	}

	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName(task),
			Namespace: namespace,
			Annotations: map[string]string{
				k8smanifest.AnnotationTaskID:   task.ID,
				k8smanifest.AnnotationAttempt:  strconv.Itoa(max(task.Attempt, 1)),
				k8smanifest.AnnotationRunID:    task.RunID,
				k8smanifest.AnnotationStepName: task.StepName,
			},
			Labels: l.jobLabels(task),
		},
		Spec: batchv1.JobSpec{
			TTLSecondsAfterFinished: ttl,
			BackoffLimit:            &backoffLimit,
			ActiveDeadlineSeconds:   activeDeadlineSeconds(step.Options.Timeout),
			Template:                podTemplate,
		},
	}, nil
}

// activeDeadlineSeconds converts step.options.timeout (seconds, 0 = unlimited)
// into a Job-level deadline. On k8s Kubernetes is the only owner of the limit:
// it stops the pod and marks the Job failed, which the runtime then reports.
func activeDeadlineSeconds(timeoutSeconds int) *int64 {
	if timeoutSeconds <= 0 {
		return nil
	}
	v := int64(timeoutSeconds)
	return &v
}

func decodeTaskStep(task *proto.Task) pipeline.Step {
	var step pipeline.Step
	if len(task.Step) == 0 {
		return step
	}
	_ = json.Unmarshal(task.Step, &step)
	return step
}

func buildEnvVars(env []manifest.EnvVar, extra ...[]string) []corev1.EnvVar {
	merged := make(map[string]string, len(env))
	for _, e := range env {
		merged[e.Name] = e.Value
	}
	for _, values := range extra {
		for _, entry := range values {
			key, value, ok := strings.Cut(entry, "=")
			if ok && key != "" {
				merged[key] = value
			}
		}
	}
	if len(merged) == 0 {
		return nil
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]corev1.EnvVar, 0, len(keys))
	for _, k := range keys {
		out = append(out, corev1.EnvVar{Name: k, Value: merged[k]})
	}
	return out
}

func k8sResources(d manifest.DriverSpec) manifest.ResourceSpec {
	if d.K8s != nil {
		return d.K8s.Resources
	}
	return manifest.ResourceSpec{}
}

func buildResourceRequirements(resources manifest.ResourceSpec) (corev1.ResourceRequirements, error) {
	reqs := corev1.ResourceList{}
	limits := corev1.ResourceList{}
	if resources.CPU != "" {
		qty, err := resource.ParseQuantity(resources.CPU)
		if err != nil {
			return corev1.ResourceRequirements{}, fmt.Errorf("invalid k8s cpu %q: %w", resources.CPU, err)
		}
		reqs[corev1.ResourceCPU] = qty
		limits[corev1.ResourceCPU] = qty
	}
	if resources.Memory != "" {
		qty, err := resource.ParseQuantity(resources.Memory)
		if err != nil {
			return corev1.ResourceRequirements{}, fmt.Errorf("invalid k8s memory %q: %w", resources.Memory, err)
		}
		reqs[corev1.ResourceMemory] = qty
		limits[corev1.ResourceMemory] = qty
	}
	if resources.GPU != "" {
		qty, err := resource.ParseQuantity(resources.GPU)
		if err != nil {
			return corev1.ResourceRequirements{}, fmt.Errorf("invalid k8s gpu %q: %w", resources.GPU, err)
		}
		name := corev1.ResourceName("nvidia.com/gpu")
		reqs[name] = qty
		limits[name] = qty
	}
	return corev1.ResourceRequirements{Requests: reqs, Limits: limits}, nil
}

// buildStepPodTemplate constructs the pod template for a pipeline step Job.
// It starts from the server's default and step.Driver.K8s.PodTemplate, so all user-defined pod
// fields (nodeSelector, tolerations, labels, schedulerName, etc.) are preserved,
// then overlays piper-required init container, step container, and volumes.
func (l *Launcher) buildStepPodTemplate(step pipeline.Step, image string, dirs StepDirs, agentArgs []string, extraEnv ...[]string) (corev1.PodTemplateSpec, error) {
	if !strings.HasPrefix(dirs.Input, "/") || !strings.HasPrefix(dirs.Output, "/") {
		return corev1.PodTemplateSpec{}, fmt.Errorf("step input and output dirs must be absolute container paths")
	}
	// Stage 1: the server's default with the step's own template on top.
	tpl := *l.cfg.PodTemplate.DeepCopy()
	if step.Driver.K8s != nil {
		tpl = manifest.MergePodTemplate(tpl, step.Driver.K8s.PodTemplate)
	}
	tpl.Spec.RestartPolicy = corev1.RestartPolicyNever
	// Stage 2: piper-required init container (copy agent binary).
	tpl.Spec.InitContainers = append([]corev1.Container{
		{
			Name:            "agent-init",
			Image:           l.cfg.AgentImage,
			ImagePullPolicy: corev1.PullPolicy(l.cfg.AgentImagePullPolicy),
			Command:         []string{"cp", agentBinarySrc, agentBinaryDst},
			VolumeMounts:    []corev1.VolumeMount{{Name: "piper-tools", MountPath: "/piper-tools"}},
		},
	}, tpl.Spec.InitContainers...)

	// Stage 3: the step's container. The template's own of that name is the
	// start, and any other is a sidecar.
	c := k8smanifest.NamedContainer(&tpl, StepContainer)
	c.Image = image
	if k := step.Driver.K8s; k != nil && k.ImagePullPolicy != "" {
		c.ImagePullPolicy = corev1.PullPolicy(k.ImagePullPolicy)
	} else if c.ImagePullPolicy == "" {
		c.ImagePullPolicy = corev1.PullIfNotPresent
	}
	c.Command, c.Args = []string{agentBinaryDst}, agentArgs
	c.Env = append(c.Env, buildEnvVars(step.Options.Env, extraEnv...)...)
	if res := k8sResources(step.Driver); res != (manifest.ResourceSpec{}) {
		resources, err := buildResourceRequirements(res)
		if err != nil {
			return corev1.PodTemplateSpec{}, err
		}
		c.Resources = resources
	}
	c.VolumeMounts = append(c.VolumeMounts,
		corev1.VolumeMount{Name: "piper-tools", MountPath: "/piper-tools"},
		corev1.VolumeMount{Name: "piper-outputs", MountPath: dirs.Output},
		corev1.VolumeMount{Name: "piper-inputs", MountPath: dirs.Input},
	)

	// Stage 4: piper-required volumes (append; user volumes preserved).
	tpl.Spec.Volumes = append(tpl.Spec.Volumes,
		corev1.Volume{Name: "piper-tools", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		corev1.Volume{Name: "piper-outputs", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		corev1.Volume{Name: "piper-inputs", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	)

	return tpl, nil
}

// jobName generates the K8s Job name.
// Format: piper-{runID}-{stepName}[-a{attempt}], made K8s-safe by
// k8smanifest.SafeName (over-long names are cut and hash-suffixed).
func jobName(task *proto.Task) string {
	raw := "piper-" + task.RunID + "-" + task.StepName
	if task.Attempt > 1 {
		raw = fmt.Sprintf("%s-a%d", raw, task.Attempt)
	}
	return k8smanifest.SafeName(raw)
}
