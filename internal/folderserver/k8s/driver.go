// Package k8sdriver implements folderserver.Driver directly in-process against
// a Kubernetes cluster.
//
// A pod cannot reach Piper's local filesystem: internal/access gives this driver
// a fetch (Folder.Fetch) and the pod pulls its own bytes through the
// installation's /store with the project token, using an init container
// ("/piper internal artifact-download") that alone mounts the server's access
// Secret. Raw store credentials never reach the pod.
package k8sdriver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/workloadlog"
)

// artifactDownloadDir is the artifact volume mount inside the fetcher image.
// It must not be below /piper: that path is the piper executable in the
// fetcher image, so an OCI runtime cannot create /piper/model as a mountpoint.
// The server's container mounts the same volume at Spec.MountPath.
const artifactDownloadDir = "/piper-artifact"

// defaultPort is the port of a server without one. Every server has its own
// address, so there is nothing to choose.
const defaultPort = 8000

// accessMountDir and accessFileKey place the access Secret inside the
// artifact-download init container: /piper-access/access.json.
const (
	accessMountDir = "/piper-access"
	accessFileKey  = "access.json"
	accessVolume   = "piper-access"
	folderVolume   = "model"
)

// Config configures an instance of the driver. Kind, ObjectName and SecretPrefix keep
// its servers apart from those of the other instances in the same namespaces.
type Config struct {
	Kind         string                              // workload label and container name
	ObjectName   func(projectID, name string) string // of the Deployment, Service and Ingress
	SecretPrefix string                              // of the access Secrets
	ClusterName  string
	Namespaces   []string
	Client       kubernetes.Interface
	// ArtifactFetcherImage runs `/piper internal artifact-download` as an
	// init container: the image of the pipeline runner pods
	// (cfg.Runtime.K8s.PipelineRunnerImage), which has the piper binary.
	ArtifactFetcherImage string
	ArtifactPullPolicy   corev1.PullPolicy
	// PodTemplate is the server's default: a workload's own is merged onto it.
	PodTemplate corev1.PodTemplateSpec
	// EnvResolver expands credentialRef entries in spec.Options.Env. Optional.
	EnvResolver k8smanifest.EnvResolver
	// ObserveInterval controls how often Observe polls Deployment status.
	// Zero means 2s.
	ObserveInterval time.Duration
	ReportStatus    func(projectID, name, status, reason, endpoint string) error
}

// Driver implements folderserver.Driver directly against a Kubernetes cluster.
// Call Observe once at startup (as a long-running background goroutine) to
// detect Deployment readiness transitions. There is no
// Recover: Deployments/Services/Secrets are external K8s objects Observe
// rediscovers on its own on every tick (same reasoning as the notebook K8s
// driver).
type Driver struct {
	cfg Config

	// observeMu keeps Stop out of an Observe tick, which would otherwise
	// report what it listed before the Deployment was deleted.
	observeMu sync.Mutex
}

// New constructs a Driver. cfg.Kind, ObjectName, SecretPrefix, Client, Namespaces and
// ReportStatus are required.
func New(cfg Config) (*Driver, error) {
	if cfg.Kind == "" || cfg.ObjectName == nil || cfg.SecretPrefix == "" {
		return nil, fmt.Errorf("k8sdriver: Kind, ObjectName and SecretPrefix are required")
	}
	if cfg.Client == nil {
		return nil, fmt.Errorf("k8sdriver: Client is required")
	}
	if len(cfg.Namespaces) == 0 {
		return nil, fmt.Errorf("k8sdriver: at least one namespace is required")
	}
	if cfg.ReportStatus == nil {
		return nil, fmt.Errorf("k8sdriver: ReportStatus is required")
	}
	if cfg.ObserveInterval <= 0 {
		cfg.ObserveInterval = 2 * time.Second
	}
	return &Driver{cfg: cfg}, nil
}

// ValidateSpec implements folderserver.Driver: placement.runtime is empty or k8s,
// driver.k8s.image is set, driver.k8s.namespace is in runtime.namespaces, and
// the exposure templates leave Piper's labels and annotations alone.
func (d *Driver) ValidateSpec(spec folderserver.Spec) error {
	if err := manifest.ValidateRuntimePlacement(spec.Driver.Placement, manifest.RuntimeK8s); err != nil {
		return err
	}
	k8s := spec.Driver.K8s
	if k8s == nil || k8s.Image == "" {
		return fmt.Errorf("driver.k8s.image is required")
	}
	if k8s.Namespace == "" {
		return fmt.Errorf("driver.k8s.namespace is required")
	}
	if !slices.Contains(d.cfg.Namespaces, k8s.Namespace) {
		return fmt.Errorf("driver.k8s.namespace %q is not in runtime.namespaces (%s)", k8s.Namespace, strings.Join(d.cfg.Namespaces, ", "))
	}
	piper := d.objectMeta(spec)
	if t := k8s.ServiceTemplate; t != nil {
		if err := rejectPiperKeys(t.ObjectMeta, piper); err != nil {
			return fmt.Errorf("driver.k8s.service_template: %w", err)
		}
	}
	if t := k8s.IngressTemplate; t != nil {
		if err := rejectPiperKeys(t.ObjectMeta, piper); err != nil {
			return fmt.Errorf("driver.k8s.ingress_template: %w", err)
		}
	}
	return nil
}

// Deploy creates the server's Service, its Ingress if it has one, and its
// Deployment, with the access Secret and init container that fetch the folder.
// Stop has ended any earlier deployment. Returns immediately; its
// states are reported by Observe.
func (d *Driver) Deploy(ctx context.Context, spec folderserver.Spec) (folderserver.Placement, error) {
	var none folderserver.Placement
	projectID, name := spec.ProjectID, spec.Name
	if spec.Port == 0 {
		spec.Port = defaultPort
	}
	if spec.Driver.K8s == nil || spec.Driver.K8s.Image == "" {
		return none, fmt.Errorf("k8sdriver: driver.k8s.image is required")
	}

	fetch := spec.Folder.Fetch
	if fetch == nil || fetch.Key == "" {
		return none, fmt.Errorf("k8sdriver: the folder has no fetch plan")
	}
	if d.cfg.ArtifactFetcherImage == "" {
		return none, fmt.Errorf("k8sdriver: artifact fetcher image is required")
	}
	if len(spec.Command) == 0 {
		return none, fmt.Errorf("k8sdriver: run.command is required")
	}

	ns := spec.Driver.K8s.Namespace
	if ns == "" {
		return none, fmt.Errorf("k8sdriver: driver.k8s.namespace is required")
	}
	if !slices.Contains(d.cfg.Namespaces, ns) {
		return none, fmt.Errorf("k8sdriver: namespace %q is not allowed", ns)
	}

	replicas := int32(spec.Driver.K8s.Replicas)
	if replicas == 0 {
		replicas = 1
	}
	meta := d.objectMeta(spec)
	resourceName, labels := meta.Name, meta.Labels
	accessSecret := d.accessSecretName(projectID, name)

	resReqs, err := resourceRequirements(spec.Driver.K8s.Resources)
	if err != nil {
		return none, err
	}

	env, secretData, err := k8smanifest.WorkloadEnv(ctx, d.cfg.EnvResolver, projectID, spec.Options.Env, accessSecret)
	if err != nil {
		return none, fmt.Errorf("env resolution: %w", err)
	}
	if secretData[accessFileKey], err = json.Marshal(fetch.Access); err != nil {
		return none, fmt.Errorf("k8sdriver: marshal access: %w", err)
	}
	if err := k8smanifest.UpsertSecret(ctx, d.cfg.Client, ns, accessSecret, labels, secretData); err != nil {
		return none, fmt.Errorf("k8sdriver: %w", err)
	}

	// The server's default with the user's pod_template on top is the start;
	// Piper sets what makes the pod this server on top of both.
	podTemplate := manifest.MergePodTemplate(d.cfg.PodTemplate, spec.Driver.K8s.PodTemplate)
	if podTemplate.Labels == nil {
		podTemplate.Labels = map[string]string{}
	}
	maps.Copy(podTemplate.Labels, labels)

	c := k8smanifest.NamedContainer(&podTemplate, d.cfg.Kind)
	c.Image = spec.Driver.K8s.Image
	if policy := spec.Driver.K8s.ImagePullPolicy; policy != "" {
		c.ImagePullPolicy = corev1.PullPolicy(policy)
	}
	var piperEnv []corev1.EnvVar
	given := spec.Env(spec.MountPath, spec.Port)
	for _, key := range slices.Sorted(maps.Keys(given)) {
		piperEnv = append(piperEnv, corev1.EnvVar{Name: key, Value: given[key]})
	}
	c.Env = append(append(piperEnv, c.Env...), env...)
	command := spec.Argv(argEnv(c.Env))
	c.Command, c.Args = []string{command[0]}, command[1:]
	if spec.Driver.K8s.Resources != (manifest.ResourceSpec{}) {
		c.Resources = resReqs
	}
	c.Ports = []corev1.ContainerPort{{ContainerPort: int32(spec.Port)}}
	c.StartupProbe = startupProbe(spec)
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{Name: folderVolume, MountPath: spec.MountPath, ReadOnly: true})

	podTemplate.Spec.InitContainers = append([]corev1.Container{{
		Name:            "artifact-download",
		Image:           d.cfg.ArtifactFetcherImage,
		ImagePullPolicy: d.cfg.ArtifactPullPolicy,
		Command:         []string{"/piper"},
		Args: []string{
			"internal", "artifact-download",
			"--access-file", accessMountDir + "/" + accessFileKey,
			"--prefix", fetch.Key,
			"--destination", artifactDownloadDir,
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: folderVolume, MountPath: artifactDownloadDir},
			{Name: accessVolume, MountPath: accessMountDir, ReadOnly: true},
		},
	}}, podTemplate.Spec.InitContainers...)
	podTemplate.Spec.Volumes = append(podTemplate.Spec.Volumes,
		corev1.Volume{Name: folderVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		// 0444: the fetcher runs as whatever user its image declares and
		// secret files are root-owned. Only the init container mounts it.
		corev1.Volume{Name: accessVolume, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName:  accessSecret,
			Items:       []corev1.KeyToPath{{Key: accessFileKey, Path: accessFileKey}},
			DefaultMode: ptrInt32(0o444),
		}}},
	)

	deployment := &appsv1.Deployment{
		ObjectMeta: meta,
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: podTemplate,
		},
	}

	// The Deployment is last: Observe reports a server by its Deployment, and
	// would replace the reason of a Service or Ingress the cluster refused.
	k8sSvc, err := d.cfg.Client.CoreV1().Services(ns).Create(ctx, serviceObject(spec, meta), metav1.CreateOptions{})
	if err != nil {
		return none, fmt.Errorf("k8sdriver: create service: %w", err)
	}
	if spec.Driver.K8s.IngressTemplate != nil {
		if _, err := d.cfg.Client.NetworkingV1().Ingresses(ns).Create(ctx, ingressObject(spec, meta, k8sSvc), metav1.CreateOptions{}); err != nil {
			return none, fmt.Errorf("k8sdriver: create ingress: %w", err)
		}
	}
	if _, err := d.cfg.Client.AppsV1().Deployments(ns).Create(ctx, deployment, metav1.CreateOptions{}); err != nil {
		return none, fmt.Errorf("k8sdriver: create deployment: %w", err)
	}

	return folderserver.Placement{
		Endpoint:  fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", resourceName, ns, spec.Port),
		Namespace: ns,
	}, nil
}

// Stop deletes the server's Service and its Ingress, waits until they are gone,
// then deletes its Deployment and access Secret and reports it stopped.
func (d *Driver) Stop(ctx context.Context, s folderserver.Server) error {
	name := d.objectName(s.ProjectID, s.Name)
	ns, err := storedNamespace(s)
	if err != nil {
		return err
	}
	if err := d.removeAddress(ctx, ns, name); err != nil {
		return err
	}
	d.observeMu.Lock()
	defer d.observeMu.Unlock()
	if err := d.cfg.Client.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	if err := d.cfg.Client.CoreV1().Secrets(ns).Delete(ctx, d.accessSecretName(s.ProjectID, s.Name), metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	return d.cfg.ReportStatus(s.ProjectID, s.Name, folderserver.StatusStopped, "", "")
}

// storedNamespace is where Deploy put s. The YAML says it also when Deploy
// failed and recorded no namespace.
func storedNamespace(s folderserver.Server) (string, error) {
	_, driver, err := s.Blocks()
	if err != nil {
		return "", fmt.Errorf("k8sdriver: %w", err)
	}
	k8s := driver.K8s
	if k8s == nil || k8s.Namespace == "" {
		return "", fmt.Errorf("k8sdriver: the stored YAML has no namespace")
	}
	return k8s.Namespace, nil
}

// Logs reads the log of the server's newest pod.
func (d *Driver) Logs(ctx context.Context, s folderserver.Server, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	ns, err := storedNamespace(s)
	if err != nil {
		return err
	}
	// Before the Deployment: Stop deletes the Secret after it, so the values of
	// a Deployment that is still there have been read.
	secrets, err := k8smanifest.SecretEnvValues(ctx, d.cfg.Client, ns, d.accessSecretName(s.ProjectID, s.Name))
	if err != nil {
		return fmt.Errorf("k8sdriver: read env values: %w", err)
	}
	deployment, err := d.cfg.Client.AppsV1().Deployments(ns).Get(ctx, d.objectName(s.ProjectID, s.Name), metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("k8sdriver: get deployment: %w", err)
	}
	pod, err := k8smanifest.NewestPod(ctx, d.cfg.Client, ns, deployment.Spec.Selector)
	if err != nil || pod == nil {
		return err
	}
	return k8smanifest.ReadPodLog(ctx, d.cfg.Client, pod, d.cfg.Kind, cursor, follow,
		workloadlog.Masked(emit, func() ([]string, error) { return secrets, nil }))
}

// RemoveLog has nothing to do: the log is gone with the pod.
func (d *Driver) RemoveLog(context.Context, folderserver.Server) error { return nil }

// accessSecretName is the server's access Secret. Every Secret Piper
// creates starts with "piper-", which a user pod_template may not reference.
func (d *Driver) accessSecretName(projectID, name string) string {
	sum := sha256.Sum256([]byte(projectID + "\x00" + name))
	return d.cfg.SecretPrefix + hex.EncodeToString(sum[:])[:16] + "-access"
}

// startupProbe is the health check the other runtimes make once after a start
// (process.WaitReady). A probe accepts only 2xx and 3xx, so for the default
// path, which any answer satisfies there, it asks for an open port. The limit
// is folderserver.StartLimit.
func startupProbe(spec folderserver.Spec) *corev1.Probe {
	port := intstr.FromInt32(int32(spec.Port))
	const period = 2
	probe := &corev1.Probe{PeriodSeconds: period, TimeoutSeconds: 2, FailureThreshold: int32(folderserver.StartLimit.Seconds()) / period}
	if spec.HealthPath == "" || spec.HealthPath == "/" {
		probe.TCPSocket = &corev1.TCPSocketAction{Port: port}
	} else {
		probe.HTTPGet = &corev1.HTTPGetAction{Path: spec.HealthPath, Port: port}
	}
	return probe
}

func ptrInt32(v int32) *int32 { return &v }

// argEnv is what $VAR in run.command expands to. A value kept in a Secret
// becomes $(VAR), which the kubelet expands, so it is not written into the pod.
func argEnv(env []corev1.EnvVar) map[string]string {
	out := make(map[string]string, len(env))
	for _, e := range env {
		out[e.Name] = e.Value
		if e.ValueFrom != nil {
			out[e.Name] = "$(" + e.Name + ")"
		}
	}
	return out
}

// Observe polls the instance's Deployments in each configured namespace and
// reports their status via cfg.ReportStatus. Call once at
// startup as a long-running background goroutine.
func (d *Driver) Observe(ctx context.Context) {
	ticker := time.NewTicker(d.cfg.ObserveInterval)
	defer ticker.Stop()
	d.observeOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.observeOnce(ctx)
		}
	}
}

func (d *Driver) observeOnce(ctx context.Context) {
	d.observeMu.Lock()
	defer d.observeMu.Unlock()
	selector := k8smanifest.ManagedSelector() + "," + k8smanifest.LabelWorkloadKind + "=" + d.cfg.Kind
	for _, ns := range d.cfg.Namespaces {
		items, err := d.cfg.Client.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			continue
		}
		for i := range items.Items {
			deployment := &items.Items[i]
			name := deployment.Annotations[k8smanifest.AnnotationWorkloadID]
			projectID := deployment.Annotations[k8smanifest.AnnotationProjectID]
			status := observedDeploymentStatus(deployment)
			reason := ""
			if status == folderserver.StatusStarting {
				if reason = k8smanifest.PodFailureReason(ctx, d.cfg.Client, ns, deployment.Spec.Selector); reason != "" {
					status = folderserver.StatusFailed
				}
			} else if status == folderserver.StatusFailed {
				reason = replicaFailureReason(deployment)
			}
			if projectID == "" || name == "" {
				continue
			}
			if err := d.cfg.ReportStatus(projectID, name, status, reason, ""); err != nil {
				if errors.Is(err, folderserver.ErrNotFound) {
					slog.Debug("k8sdriver: workload has no row", "project_id", projectID, "name", name, "namespace", ns, "deployment", deployment.Name)
					continue
				}
				slog.Warn("k8sdriver: report status failed", "name", name, "status", status, "err", err)
			}
		}
	}
}

func observedDeploymentStatus(deployment *appsv1.Deployment) string {
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	if desired == 0 {
		return folderserver.StatusStopped
	}
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentReplicaFailure && condition.Status == corev1.ConditionTrue {
			return folderserver.StatusFailed
		}
	}
	if deployment.Status.ReadyReplicas >= desired {
		return folderserver.StatusRunning
	}
	return folderserver.StatusStarting
}

func replicaFailureReason(deployment *appsv1.Deployment) string {
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentReplicaFailure && condition.Status == corev1.ConditionTrue {
			return condition.Message
		}
	}
	return ""
}

func workloadKey(projectID, name string) string { return projectID + ":" + name }

func (d *Driver) objectName(projectID, name string) string {
	return k8smanifest.SafeName(d.cfg.ObjectName(projectID, name))
}

func resourceRequirements(res manifest.ResourceSpec) (corev1.ResourceRequirements, error) {
	resReqs := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{},
		Limits:   corev1.ResourceList{},
	}
	if res.CPU != "" {
		q, err := resource.ParseQuantity(res.CPU)
		if err != nil {
			return corev1.ResourceRequirements{}, fmt.Errorf("invalid k8s cpu %q: %w", res.CPU, err)
		}
		resReqs.Requests[corev1.ResourceCPU] = q
		resReqs.Limits[corev1.ResourceCPU] = q
	}
	if res.Memory != "" {
		q, err := resource.ParseQuantity(res.Memory)
		if err != nil {
			return corev1.ResourceRequirements{}, fmt.Errorf("invalid k8s memory %q: %w", res.Memory, err)
		}
		resReqs.Requests[corev1.ResourceMemory] = q
		resReqs.Limits[corev1.ResourceMemory] = q
	}
	if res.GPU != "" {
		q, err := resource.ParseQuantity(res.GPU)
		if err != nil {
			return corev1.ResourceRequirements{}, fmt.Errorf("invalid k8s gpu %q: %w", res.GPU, err)
		}
		resReqs.Limits["nvidia.com/gpu"] = q
	}
	return resReqs, nil
}

var _ folderserver.Driver = (*Driver)(nil)
