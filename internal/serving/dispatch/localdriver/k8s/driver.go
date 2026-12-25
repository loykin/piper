// Package k8sdriver implements serving.Driver directly in-process against
// a Kubernetes cluster — no remote runtime/tunnel involved, mirroring
// the Pipeline direct-runtime treatment (docs/architecture/execution-model.md) and the notebook
// domain's internal/notebook/dispatch/localdriver/k8s package's shape. Separate
// package from the docker/process serving localdriver for the same reason
// notebook's is: the remote K8s runtime never implemented the shared
// low-level servingdriver.Driver interface docker/process share.
//
// Unlike docker/baremetal direct-runtime (access.Planner.Model gives them a
// host folder), a K8s pod cannot reach Piper's local filesystem at all: the
// planner gives this driver a fetch (ModelPlan.Fetch) and the pod pulls its
// own bytes through the installation's /store with the project token, using
// an init container ("/piper internal artifact-download") that alone mounts
// the per-service access Secret. Raw store credentials never reach the pod.
package k8sdriver

import (
	"bufio"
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

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/manifest/k8s/reported"
	iprocess "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/serving/servingdriver"
)

// artifactDownloadDir is the artifact volume mount inside the fetcher image.
// It must not be below /piper: that path is the piper executable in the
// fetcher image, so an OCI runtime cannot create /piper/model as a mountpoint.
// The serving container mounts the same volume at ContainerModelDir.
const artifactDownloadDir = "/piper-artifact"

// accessMountDir and accessFileKey place the access Secret inside the
// artifact-download init container: /piper-access/access.json.
const (
	accessMountDir = "/piper-access"
	accessFileKey  = "access.json"
	accessVolume   = "piper-access"
	modelVolume    = "model"
)

// Config configures a direct, in-process K8s serving driver.
type Config struct {
	ClusterName string
	Namespaces  []string
	Client      kubernetes.Interface
	// ArtifactFetcherImage runs `/piper internal artifact-download` as an
	// init container when the model comes from a stored artifact. Reuse
	// the same image Pipeline's K8s runtime already uses for runner pods
	// (cfg.Runtime.K8s.PipelineRunnerImage) — it's the same piper binary.
	ArtifactFetcherImage string
	ArtifactPullPolicy   corev1.PullPolicy
	LogStore             logsink.Store
	// EnvResolver expands credentialRef entries in spec.Options.Env. Optional.
	EnvResolver k8smanifest.EnvResolver
	// ObserveInterval controls how often Observe polls Deployment status.
	// Zero means 2s.
	ObserveInterval time.Duration
	// ReportStatus mirrors internal/serving/dispatch/localdriver.Config.ReportStatus's
	// signature exactly so piper.go can wire the same servingMgr.UpdateStatus
	// closure shape for every runtime.type.
	ReportStatus func(projectID, name, status, reason, endpoint string) error
}

// Driver implements serving.Driver directly against a Kubernetes cluster.
// Call Observe once at startup (as a long-running background goroutine) to
// detect Deployment readiness transitions and stream pod logs. There is no
// Recover: Deployments/Services/Secrets are external K8s objects Observe
// rediscovers on its own on every tick (same reasoning as the notebook K8s
// driver; the remote K8s runtime doesn't implement Recoverable either).
type Driver struct {
	cfg Config

	// observeMu keeps Stop out of an Observe tick, which would otherwise
	// report what it listed before the Deployment was deleted.
	observeMu sync.Mutex

	// reported drops repeated status reports per "projectID:name".
	reported *reported.Tracker

	logMu      sync.Mutex
	logGens    map[string]uint64
	logCancels map[string]context.CancelFunc
}

// New constructs a Driver. cfg.Client, cfg.Namespaces, and cfg.ReportStatus are required.
func New(cfg Config) (*Driver, error) {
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
	return &Driver{
		cfg:        cfg,
		reported:   reported.New(),
		logGens:    make(map[string]uint64),
		logCancels: make(map[string]context.CancelFunc),
	}, nil
}

// ValidateSpec implements serving.Driver: placement.runtime is empty or k8s,
// driver.k8s.image is set and driver.k8s.namespace is in runtime.namespaces.
func (d *Driver) ValidateSpec(spec serving.ModelService) error {
	if err := manifest.ValidateRuntimePlacement(spec.Spec.Driver.Placement, manifest.RuntimeK8s); err != nil {
		return err
	}
	k8s := spec.Spec.Driver.K8s
	if k8s == nil || k8s.Image == "" {
		return fmt.Errorf("driver.k8s.image is required")
	}
	if k8s.Namespace == "" {
		return fmt.Errorf("driver.k8s.namespace is required")
	}
	if !slices.Contains(d.cfg.Namespaces, k8s.Namespace) {
		return fmt.Errorf("driver.k8s.namespace %q is not in runtime.namespaces (%s)", k8s.Namespace, strings.Join(d.cfg.Namespaces, ", "))
	}
	return nil
}

// Deploy creates (or updates) the service's Deployment and Service and the
// access Secret and init container that fetch model.Fetch. Returns immediately with
// status=starting; the real "running" transition is only ever reported
// later, asynchronously, by Observe.
func (d *Driver) Deploy(ctx context.Context, spec serving.ModelService, model serving.ResolvedModel, yamlStr string) (*serving.Service, error) {
	projectID := spec.Metadata.ProjectID
	name := spec.Metadata.Name
	rt := spec.Spec.Run
	if spec.Spec.Driver.K8s == nil || spec.Spec.Driver.K8s.Image == "" {
		return nil, fmt.Errorf("k8sdriver: driver.k8s.image is required")
	}

	if model.Fetch == nil || model.Fetch.Key == "" {
		return nil, fmt.Errorf("k8sdriver: the model has no fetch plan")
	}
	if d.cfg.ArtifactFetcherImage == "" {
		return nil, fmt.Errorf("k8sdriver: artifact fetcher image is required")
	}
	modelDir := servingdriver.ContainerModelDir

	if len(rt.Command) == 0 {
		return nil, fmt.Errorf("k8sdriver: run.command is required")
	}
	if rt.Port == 0 {
		return nil, fmt.Errorf("k8sdriver: run.port is required")
	}

	ns := spec.Spec.Driver.K8s.Namespace
	if ns == "" {
		return nil, fmt.Errorf("k8sdriver: driver.k8s.namespace is required")
	}
	if !slices.Contains(d.cfg.Namespaces, ns) {
		return nil, fmt.Errorf("k8sdriver: namespace %q is not allowed", ns)
	}

	replicas := int32(spec.Spec.Driver.K8s.Replicas)
	if replicas == 0 {
		replicas = 1
	}
	resourceName := servingResourceName(projectID, name)
	accessSecret := accessSecretName(projectID, name)
	labels := d.k8sLabels("serving", servingKey(projectID, name))
	annotations := k8smanifest.WorkloadAnnotations(name)
	annotations[k8smanifest.AnnotationProjectID] = projectID

	resReqs, err := servingResourceRequirements(spec.Spec.Driver.K8s.Resources)
	if err != nil {
		return nil, err
	}

	env, secretData, err := k8smanifest.WorkloadEnv(ctx, d.cfg.EnvResolver, projectID, spec.Spec.Options.Env, accessSecret)
	if err != nil {
		return nil, fmt.Errorf("serving env resolution: %w", err)
	}
	if secretData[accessFileKey], err = json.Marshal(model.Fetch.Access); err != nil {
		return nil, fmt.Errorf("k8sdriver: marshal access: %w", err)
	}
	if err := k8smanifest.UpsertSecret(ctx, d.cfg.Client, ns, accessSecret, labels, secretData); err != nil {
		return nil, fmt.Errorf("k8sdriver: %w", err)
	}

	// The user's pod_template is the start; Piper sets what makes the pod
	// this service on top of it.
	podTemplate := *spec.Spec.Driver.K8s.PodTemplate.DeepCopy()
	if podTemplate.Labels == nil {
		podTemplate.Labels = map[string]string{}
	}
	maps.Copy(podTemplate.Labels, labels)

	c := k8smanifest.NamedContainer(&podTemplate, "serving")
	c.Image = spec.Spec.Driver.K8s.Image
	c.ImagePullPolicy = corev1.PullPolicy(spec.Spec.Driver.K8s.ImagePullPolicy)
	c.Env = append(append([]corev1.EnvVar{
		{Name: "PIPER_MODEL_DIR", Value: modelDir},
		{Name: "PIPER_SERVICE_NAME", Value: name},
	}, c.Env...), env...)
	command := iprocess.ExpandArgs(rt.Command, argEnv(c.Env))
	c.Command, c.Args = []string{command[0]}, command[1:]
	if spec.Spec.Driver.K8s.Resources != (manifest.ResourceSpec{}) {
		c.Resources = resReqs
	}
	c.Ports = []corev1.ContainerPort{{ContainerPort: int32(rt.Port)}}
	c.StartupProbe = startupProbe(rt)
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{Name: modelVolume, MountPath: modelDir, ReadOnly: true})

	podTemplate.Spec.InitContainers = append([]corev1.Container{{
		Name:            "artifact-download",
		Image:           d.cfg.ArtifactFetcherImage,
		ImagePullPolicy: d.cfg.ArtifactPullPolicy,
		Command:         []string{"/piper"},
		Args: []string{
			"internal", "artifact-download",
			"--access-file", accessMountDir + "/" + accessFileKey,
			"--prefix", model.Fetch.Key,
			"--destination", artifactDownloadDir,
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: modelVolume, MountPath: artifactDownloadDir},
			{Name: accessVolume, MountPath: accessMountDir, ReadOnly: true},
		},
	}}, podTemplate.Spec.InitContainers...)
	podTemplate.Spec.Volumes = append(podTemplate.Spec.Volumes,
		corev1.Volume{Name: modelVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		// 0444: the fetcher runs as whatever user its image declares and
		// secret files are root-owned. Only the init container mounts it.
		corev1.Volume{Name: accessVolume, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName:  accessSecret,
			Items:       []corev1.KeyToPath{{Key: accessFileKey, Path: accessFileKey}},
			DefaultMode: ptrInt32(0o444),
		}}},
	)

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: resourceName, Namespace: ns, Labels: labels, Annotations: annotations},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: podTemplate,
		},
	}
	apiDeployments := d.cfg.Client.AppsV1().Deployments(ns)
	if existing, err := apiDeployments.Get(ctx, resourceName, metav1.GetOptions{}); err == nil {
		deployment.ResourceVersion = existing.ResourceVersion
		if _, err := apiDeployments.Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
			return nil, fmt.Errorf("k8sdriver: update deployment: %w", err)
		}
	} else if k8serrors.IsNotFound(err) {
		if _, err := apiDeployments.Create(ctx, deployment, metav1.CreateOptions{}); err != nil {
			return nil, fmt.Errorf("k8sdriver: create deployment: %w", err)
		}
	} else {
		return nil, fmt.Errorf("k8sdriver: get deployment: %w", err)
	}

	k8sSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: resourceName, Namespace: ns, Labels: labels, Annotations: annotations},
		Spec: corev1.ServiceSpec{
			Selector: labels,
			Ports:    []corev1.ServicePort{{Port: int32(rt.Port), TargetPort: intstr.FromInt32(int32(rt.Port))}},
		},
	}
	apiServices := d.cfg.Client.CoreV1().Services(ns)
	if existing, err := apiServices.Get(ctx, resourceName, metav1.GetOptions{}); err == nil {
		k8sSvc.ResourceVersion = existing.ResourceVersion
		k8sSvc.Spec.ClusterIP = existing.Spec.ClusterIP
		if _, err := apiServices.Update(ctx, k8sSvc, metav1.UpdateOptions{}); err != nil {
			return nil, fmt.Errorf("k8sdriver: update service: %w", err)
		}
	} else if k8serrors.IsNotFound(err) {
		if _, err := apiServices.Create(ctx, k8sSvc, metav1.CreateOptions{}); err != nil {
			return nil, fmt.Errorf("k8sdriver: create service: %w", err)
		}
	} else {
		return nil, fmt.Errorf("k8sdriver: get service: %w", err)
	}

	return &serving.Service{
		Name:      name,
		ProjectID: projectID,
		Artifact:  spec.Spec.Model.Label(),
		Status:    serving.StatusStarting,
		Endpoint:  fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", resourceName, ns, rt.Port),
		YAML:      yamlStr,
		Namespace: ns,
	}, nil
}

// Stop deletes the service's Deployment, Service, and access Secret, and
// forgets the deployment, so the next one of this name reports its own status.
func (d *Driver) Stop(ctx context.Context, svc *serving.Service) error {
	name := servingResourceName(svc.ProjectID, svc.Name)
	ns := svc.Namespace
	if ns == "" {
		return fmt.Errorf("k8sdriver: service namespace is required")
	}
	d.observeMu.Lock()
	defer d.observeMu.Unlock()
	if err := d.cfg.Client.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	if err := d.cfg.Client.CoreV1().Services(ns).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	if err := d.cfg.Client.CoreV1().Secrets(ns).Delete(ctx, accessSecretName(svc.ProjectID, svc.Name), metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	key := servingKey(svc.ProjectID, svc.Name)
	d.reported.Forget(key)
	d.stopLogStream(key)
	return nil
}

// accessSecretName is the per-service access Secret. Every Secret Piper
// creates starts with "piper-", which a user pod_template may not reference.
func accessSecretName(projectID, name string) string {
	sum := sha256.Sum256([]byte(projectID + "\x00" + name))
	return "piper-svc-" + hex.EncodeToString(sum[:])[:16] + "-access"
}

// startupProbe is the health check the other runtimes make once after a start
// (process.WaitReady). A probe accepts only 2xx and 3xx, so for the default
// path, which any answer satisfies there, it asks for an open port. The limit,
// 10 minutes, is a Deployment's own progress deadline.
func startupProbe(rt serving.ModelServiceRun) *corev1.Probe {
	port := intstr.FromInt32(int32(rt.Port))
	probe := &corev1.Probe{PeriodSeconds: 2, TimeoutSeconds: 2, FailureThreshold: 300}
	if rt.HealthPath == "" || rt.HealthPath == "/" {
		probe.TCPSocket = &corev1.TCPSocketAction{Port: port}
	} else {
		probe.HTTPGet = &corev1.HTTPGetAction{Path: rt.HealthPath, Port: port}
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

// Observe polls each configured namespace's serving Deployments for status
// transitions and reports changes via cfg.ReportStatus. Call once at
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
	selector := k8smanifest.ManagedSelector() + "," + k8smanifest.LabelWorkloadKind + "=serving"
	for _, ns := range d.cfg.Namespaces {
		items, err := d.cfg.Client.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			continue
		}
		for i := range items.Items {
			deployment := &items.Items[i]
			name := deployment.Annotations[k8smanifest.AnnotationWorkloadID]
			projectID := deployment.Annotations[k8smanifest.AnnotationProjectID]
			key := servingKey(projectID, name)
			status := observedDeploymentStatus(deployment)
			reason := ""
			if status == serving.StatusStarting {
				if reason = k8smanifest.PodFailureReason(ctx, d.cfg.Client, ns, deployment.Spec.Selector); reason != "" {
					status = serving.StatusFailed
				}
			} else if status == serving.StatusFailed {
				reason = replicaFailureReason(deployment)
			}
			if projectID == "" || name == "" || status == "" || !d.statusChanged(key, status) {
				continue
			}
			if err := d.cfg.ReportStatus(projectID, name, status, reason, ""); err != nil {
				if errors.Is(err, serving.ErrNotFound) {
					// No row this tick; report again next tick in case one
					// appears (a delete and redeploy reuses the name).
					d.reported.Forget(key)
					slog.Debug("k8sdriver: serving workload has no service row", "project_id", projectID, "name", name, "namespace", ns, "deployment", deployment.Name)
					continue
				}
				slog.Warn("k8sdriver: report status failed", "name", name, "status", status, "err", err)
			}
			if status == serving.StatusRunning {
				d.ensureServingLogStream(ctx, projectID, name, deployment)
			} else {
				d.stopLogStream(key)
			}
		}
	}
}

func (d *Driver) statusChanged(key, status string) bool { return d.reported.StatusChanged(key, status) }

func observedDeploymentStatus(deployment *appsv1.Deployment) string {
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	if desired == 0 {
		return serving.StatusStopped
	}
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentReplicaFailure && condition.Status == corev1.ConditionTrue {
			return serving.StatusFailed
		}
	}
	if deployment.Status.ReadyReplicas >= desired {
		return serving.StatusRunning
	}
	return serving.StatusStarting
}

func replicaFailureReason(deployment *appsv1.Deployment) string {
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentReplicaFailure && condition.Status == corev1.ConditionTrue {
			return condition.Message
		}
	}
	return ""
}

// ensureServingLogStream starts a PodLogs stream for the first running pod
// of a serving Deployment. A no-op when LogStore is not configured or a
// stream for the same key is already active.
func (d *Driver) ensureServingLogStream(ctx context.Context, projectID, name string, deployment *appsv1.Deployment) {
	if d.cfg.LogStore == nil {
		return
	}
	key := servingKey(projectID, name)
	d.logMu.Lock()
	if _, active := d.logCancels[key]; active {
		d.logMu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancel(ctx)
	d.logGens[key]++
	gen := d.logGens[key]
	d.logCancels[key] = cancel
	d.logMu.Unlock()

	ns := deployment.Namespace
	labelSelector := metav1.FormatLabelSelector(deployment.Spec.Selector)
	runID := "svc:" + name

	go func() {
		defer func() {
			d.logMu.Lock()
			if d.logGens[key] == gen {
				delete(d.logCancels, key)
			}
			d.logMu.Unlock()
		}()
		secrets, err := k8smanifest.SecretEnvValues(streamCtx, d.cfg.Client, ns, accessSecretName(projectID, name))
		if err != nil {
			return
		}
		pods, err := d.cfg.Client.CoreV1().Pods(ns).List(streamCtx, metav1.ListOptions{LabelSelector: labelSelector})
		if err != nil || len(pods.Items) == 0 {
			return
		}
		podName := pods.Items[0].Name
		req := d.cfg.Client.CoreV1().Pods(ns).GetLogs(podName, &corev1.PodLogOptions{Container: "serving", Follow: true})
		rc, err := req.Stream(streamCtx)
		if err != nil {
			return
		}
		defer func() { _ = rc.Close() }()
		sink := logsink.NewRedactingSink(logsink.NewBufferedLogSink(projectID, d.cfg.LogStore), secrets)
		defer sink.Stop()
		sc := bufio.NewScanner(rc)
		for sc.Scan() {
			sink.Append(runID, "runtime", logsink.StreamCombined, sc.Text(), time.Now())
		}
	}()
}

func (d *Driver) stopLogStream(key string) {
	d.logMu.Lock()
	defer d.logMu.Unlock()
	if cancel, ok := d.logCancels[key]; ok {
		cancel()
		delete(d.logCancels, key)
	}
}

func (d *Driver) k8sLabels(kind, id string) map[string]string {
	return k8smanifest.WorkloadLabels(d.cfg.ClusterName, kind, id)
}

func servingKey(projectID, name string) string { return projectID + ":" + name }

func servingResourceName(projectID, name string) string {
	return k8smanifest.SafeName(projectID + "--" + name)
}

func servingResourceRequirements(res manifest.ResourceSpec) (corev1.ResourceRequirements, error) {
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

var _ serving.Driver = (*Driver)(nil)
