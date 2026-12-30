// Package k8sdriver implements notebook.Driver directly in-process against
// a Kubernetes cluster — no remote runtime/tunnel involved, mirroring
// the Pipeline direct-runtime treatment (docs/architecture/execution-model.md) and the docker/baremetal
// internal/notebook/dispatch/localdriver package's shape. It is a separate
// package (not a third case in that package's driver) because K8s
// does not implement the shared low-level notebookdriver.Driver
// interface docker/process share — it talks to kubernetes.Interface
// directly, same split as internal/notebook/notebookdriver/{docker,process} vs.
// this package.
//
// Workspace file access (reading a running notebook's files for pipeline
// template snapshotting) is handled by the separate WorkspaceReader in
// workspace.go, using pod exec.
//
// Endpoint resolution assumes Piper itself runs with network reachability
// to the target namespaces' cluster-internal Service addresses (e.g. deployed as
// a pod in the same cluster it manages via runtime.k8s.in_cluster) —
// already an existing, supported deployment mode for runtime.type: k8s, not
// a new constraint introduced here.
package k8sdriver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"

	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/workloadlog"
)

// piperDataVolume is the fixed name for the piper-managed PVC volume and mount.
const piperDataVolume = "piper-data"

// Config configures a direct, in-process K8s notebook driver.
type Config struct {
	// ClusterName is an informational label only (piper.io/cluster) — not
	// used in any selector, so it's safe to leave empty.
	ClusterName string
	Namespaces  []string
	Client      kubernetes.Interface
	// PodTemplate is the server's default: a notebook's own is merged onto it.
	PodTemplate corev1.PodTemplateSpec
	// EnvResolver expands credentialRef entries in spec.Options.Env. Optional.
	EnvResolver k8smanifest.EnvResolver
	// ObserveInterval controls how often Observe polls StatefulSet status.
	// Zero means 2s.
	ObserveInterval time.Duration
	// ReportStatus mirrors internal/notebook/dispatch/localdriver.Config.ReportStatus
	// so piper.go wires the same status sink for every runtime.type.
	// Observe-driven reports carry only Status and Reason; the other fields
	// are set once, at Start, and empty means "leave unchanged".
	ReportStatus func(projectID, name string, r notebook.StatusReport) error
}

// Driver implements notebook.Driver directly against a Kubernetes cluster.
// Call Observe once at startup (as a long-running background goroutine) to
// detect StatefulSet readiness transitions — there is
// no Recover: unlike docker/process's in-memory generation-counter state,
// StatefulSets/PVCs are external K8s objects Observe rediscovers on its own
// on every tick, so a restart needs no special reattachment step.
type Driver struct {
	cfg Config

	// observeMu keeps Stop out of an Observe tick, which would otherwise
	// report what it listed before.
	observeMu sync.Mutex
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
	return &Driver{cfg: cfg}, nil
}

// ValidateSpec implements notebook.Driver: placement.runtime is empty or
// k8s, an image is set in driver.k8s or on the pod_template's notebook
// container, and the namespace is in runtime.namespaces.
func (d *Driver) ValidateSpec(spec notebook.Notebook) error {
	if err := manifest.ValidateRuntimePlacement(spec.Spec.Driver.Placement, manifest.RuntimeK8s); err != nil {
		return err
	}
	if spec.Spec.Driver.K8s == nil || resolveImage(spec.Spec.Driver.K8s.Image, spec.Spec.Driver.K8s.PodTemplate) == "" {
		return fmt.Errorf("driver.k8s.image (or a notebook container image in driver.k8s.pod_template) is required")
	}
	_, err := d.namespace(spec)
	return err
}

// ValidateNewVolume implements notebook.Driver: a new volume is a PVC of
// volume.size.
func (d *Driver) ValidateNewVolume(spec notebook.Notebook) error {
	size := spec.StorageSize()
	if size == "" {
		return fmt.Errorf("volume.size is required for k8s")
	}
	if _, err := resource.ParseQuantity(size); err != nil {
		return fmt.Errorf("invalid volume.size %q: %w", size, err)
	}
	return nil
}

// namespace returns the spec's namespace if runtime.namespaces allows it.
func (d *Driver) namespace(spec notebook.Notebook) (string, error) {
	ns := spec.K8sNamespace()
	if ns == "" {
		return "", fmt.Errorf("k8sdriver: driver.k8s.namespace is required")
	}
	if !slices.Contains(d.cfg.Namespaces, ns) {
		return "", fmt.Errorf("k8sdriver: namespace %q is not allowed (runtime.namespaces: %s)", ns, strings.Join(d.cfg.Namespaces, ", "))
	}
	return ns, nil
}

// ProvisionVolume creates the PVC backing vol.
func (d *Driver) ProvisionVolume(ctx context.Context, vol *notebook.NotebookVolume, spec notebook.Notebook) error {
	if vol.ID == "" {
		return fmt.Errorf("k8sdriver: volume id is required")
	}
	ns, err := d.namespace(spec)
	if err != nil {
		return err
	}
	size := spec.StorageSize()
	if size == "" {
		return fmt.Errorf("k8sdriver: volume.size is required")
	}
	qty, err := resource.ParseQuantity(size)
	if err != nil {
		return fmt.Errorf("k8sdriver: invalid volume.size %q: %w", size, err)
	}

	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:        notebookPVCName(vol.ID),
			Namespace:   ns,
			Labels:      d.k8sLabels("notebook-volume", vol.ID),
			Annotations: map[string]string{k8smanifest.AnnotationVolumeID: vol.ID},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: qty},
			},
		},
	}
	if sc := spec.StorageClass(); sc != "" {
		pvc.Spec.StorageClassName = &sc
	}
	if _, err := d.cfg.Client.CoreV1().PersistentVolumeClaims(ns).Create(ctx, pvc, metav1.CreateOptions{}); err != nil && !k8serrors.IsAlreadyExists(err) {
		return err
	}
	vol.WorkDir = notebook.ContainerWorkDir
	slog.Info("k8sdriver: notebook volume provisioned", "volume_id", vol.ID, "namespace", ns)
	return nil
}

// DeprovisionVolume deletes the PVC backing vol.
func (d *Driver) DeprovisionVolume(ctx context.Context, vol *notebook.NotebookVolume) error {
	if vol.ID == "" {
		return nil
	}
	ns, err := findVolumeNamespace(ctx, d.cfg.Client, d.cfg.Namespaces, vol.ID)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if err := deleteReader(ctx, d.cfg.Client, ns, vol.ID); err != nil {
		return err
	}
	if err := d.cfg.Client.CoreV1().PersistentVolumeClaims(ns).Delete(ctx, notebookPVCName(vol.ID), metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	return nil
}

// Start creates the notebook's StatefulSet and Service
// and returns immediately with status=starting — Manager never
// trusts Start's returned status for any runtime, K8s included; Observe
// reports the real "running" transition once the StatefulSet actually
// becomes ready.
func (d *Driver) Start(ctx context.Context, spec notebook.Notebook, vol *notebook.NotebookVolume, _ string) (*notebook.NotebookServer, error) {
	projectID := spec.Metadata.ProjectID
	name := spec.Metadata.Name
	if projectID == "" {
		return nil, fmt.Errorf("k8sdriver: project_id is required")
	}
	if name == "" {
		return nil, fmt.Errorf("k8sdriver: metadata.name is required")
	}
	ns, err := d.namespace(spec)
	if err != nil {
		return nil, err
	}

	resourceName := notebookWorkloadName(projectID, name)
	labels := d.k8sLabels("notebook", name)
	baseURL := fmt.Sprintf("/projects/%s/notebooks/%s/proxy/", projectID, name)
	token := uuid.NewString()
	workDir := vol.WorkDir
	if workDir == "" {
		workDir = notebook.ContainerWorkDir
	}
	replicas := int32(1)

	podTemplate := *d.cfg.PodTemplate.DeepCopy()
	if spec.Spec.Driver.K8s != nil {
		podTemplate = manifest.MergePodTemplate(podTemplate, spec.Spec.Driver.K8s.PodTemplate)
	}

	var driverImage string
	if spec.Spec.Driver.K8s != nil {
		driverImage = spec.Spec.Driver.K8s.Image
	}
	image := resolveImage(driverImage, podTemplate)
	if image == "" {
		return nil, fmt.Errorf("k8sdriver: driver.k8s.image is required")
	}

	if podTemplate.Labels == nil {
		podTemplate.Labels = make(map[string]string)
	}
	for k, v := range labels {
		podTemplate.Labels[k] = v
	}

	c := k8smanifest.NamedContainer(&podTemplate, "notebook")
	c.Image = image
	if k := spec.Spec.Driver.K8s; k != nil && k.ImagePullPolicy != "" {
		c.ImagePullPolicy = corev1.PullPolicy(k.ImagePullPolicy)
	}
	env, secretData, err := k8smanifest.WorkloadEnv(ctx, d.cfg.EnvResolver, projectID, spec.Spec.Options.Env, envSecretName(projectID, name))
	if err != nil {
		return nil, fmt.Errorf("notebook env resolution: %w", err)
	}
	c.Env = append(c.Env, env...)
	if len(secretData) > 0 {
		if err := k8smanifest.UpsertSecret(ctx, d.cfg.Client, ns, envSecretName(projectID, name), labels, secretData); err != nil {
			return nil, fmt.Errorf("k8sdriver: %w", err)
		}
	}
	var res manifest.ResourceSpec
	if spec.Spec.Driver.K8s != nil {
		res = spec.Spec.Driver.K8s.Resources
	}
	resReqs, err := notebookResourceRequirements(res)
	if err != nil {
		return nil, err
	}
	if res != (manifest.ResourceSpec{}) {
		c.Resources = resReqs
	}
	prepare := spec.Spec.Prepare.Commands()
	baseCommand := notebook.JupyterStartArgs(baseURL, token, notebook.ContainerWorkDir, 8888)
	if len(prepare) > 0 {
		c.Command = []string{"/bin/sh"}
		c.Args = append([]string{"-lc"}, process.LaunchArgs([]string{"cd " + notebook.ContainerWorkDir}, prepare, baseCommand)...)
	} else {
		c.Args = append(c.Args, baseCommand...)
	}
	c.Ports = []corev1.ContainerPort{{Name: "notebook", ContainerPort: 8888}}
	if c.ReadinessProbe == nil { // the pod_template's own stays
		// Jupyter opens the port after the prepare steps. Not a startup probe:
		// that kills the container after a time, and prepare has no limit.
		c.ReadinessProbe = &corev1.Probe{
			ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(8888)}},
			PeriodSeconds: 2,
		}
	}

	if !hasMountName(c.VolumeMounts, piperDataVolume) {
		c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{
			Name:      piperDataVolume,
			MountPath: notebook.ContainerWorkDir,
		})
	}
	if !hasVolumeName(podTemplate.Spec.Volumes, piperDataVolume) {
		podTemplate.Spec.Volumes = append(podTemplate.Spec.Volumes, corev1.Volume{
			Name: piperDataVolume,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: notebookPVCName(vol.ID),
				},
			},
		})
	}

	ann := k8smanifest.WorkloadAnnotations(name)
	ann[k8smanifest.AnnotationProjectID] = projectID
	ann[k8smanifest.AnnotationVolumeID] = vol.ID
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:        resourceName,
			Namespace:   ns,
			Labels:      labels,
			Annotations: ann,
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: podTemplate,
		},
	}

	if err := deleteReader(ctx, d.cfg.Client, ns, vol.ID); err != nil {
		return nil, err
	}
	if _, err := d.cfg.Client.AppsV1().StatefulSets(ns).Create(ctx, sts, metav1.CreateOptions{}); err != nil {
		return nil, fmt.Errorf("k8sdriver: create statefulset: %w", err)
	}

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: resourceName, Namespace: ns, Labels: labels},
		Spec: corev1.ServiceSpec{
			Selector: labels,
			Ports:    []corev1.ServicePort{{Name: "notebook", Port: 8888}},
		},
	}
	svc, err = d.cfg.Client.CoreV1().Services(ns).Create(ctx, svc, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8sdriver: create service: %w", err)
	}

	// Plain, directly reachable URL — no tunnel:// scheme. Requires Piper to
	// have cluster-internal network reachability to ns (see package doc).
	// The address, not the name: every start creates the Service anew, and
	// for some seconds the name still resolves to the one that was deleted.
	endpoint := "http://" + net.JoinHostPort(svc.Spec.ClusterIP, "8888")
	return &notebook.NotebookServer{
		Token:    token,
		WorkDir:  workDir,
		Endpoint: endpoint,
	}, nil
}

// Stop deletes the notebook's Service, StatefulSet, whose pod goes with it,
// and env Secret, and reports it stopped. The PVC stays.
func (d *Driver) Stop(ctx context.Context, nb *notebook.NotebookServer) error {
	name := notebookWorkloadName(nb.ProjectID, nb.Name)
	d.observeMu.Lock()
	defer d.observeMu.Unlock()
	for _, ns := range d.cfg.Namespaces {
		if err := d.cfg.Client.CoreV1().Services(ns).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("k8sdriver: delete service: %w", err)
		}
		if err := d.cfg.Client.AppsV1().StatefulSets(ns).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("k8sdriver: delete statefulset: %w", err)
		}
		// After the StatefulSet: Logs masks with it.
		if err := d.cfg.Client.CoreV1().Secrets(ns).Delete(ctx, envSecretName(nb.ProjectID, nb.Name), metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("k8sdriver: delete env secret: %w", err)
		}
	}
	return d.cfg.ReportStatus(nb.ProjectID, nb.Name, notebook.StatusReport{Status: notebook.StatusStopped})
}

// Logs reads the log of the notebook's pod.
func (d *Driver) Logs(ctx context.Context, nb *notebook.NotebookServer, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	name := notebookWorkloadName(nb.ProjectID, nb.Name)
	for _, ns := range d.cfg.Namespaces {
		// Before the StatefulSet: Stop deletes the Secret after it, so the values
		// of a StatefulSet that is still there have been read.
		secrets, err := k8smanifest.SecretEnvValues(ctx, d.cfg.Client, ns, envSecretName(nb.ProjectID, nb.Name))
		if err != nil {
			return fmt.Errorf("k8sdriver: read env values: %w", err)
		}
		sts, err := d.cfg.Client.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if k8serrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("k8sdriver: get statefulset: %w", err)
		}
		// The server prints its start arguments, the token among them.
		for _, c := range sts.Spec.Template.Spec.Containers {
			secrets = append(secrets, notebook.TokensInArgs(c.Args)...)
		}
		pod, err := d.cfg.Client.CoreV1().Pods(ns).Get(ctx, name+"-0", metav1.GetOptions{}) // StatefulSet pod naming
		if k8serrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("k8sdriver: get pod: %w", err)
		}
		return k8smanifest.ReadPodLog(ctx, d.cfg.Client, pod, "notebook", cursor, follow,
			workloadlog.Masked(emit, func() ([]string, error) { return secrets, nil }))
	}
	return nil
}

// RemoveLog has nothing to do: the log is gone with the pod.
func (d *Driver) RemoveLog(context.Context, *notebook.NotebookServer) error { return nil }

// envSecretName is the Secret holding a notebook's credential env. Every
// Secret Piper creates starts with "piper-", which a user pod_template may not
// reference.
func envSecretName(projectID, name string) string {
	sum := sha256.Sum256([]byte(projectID + "\x00" + name))
	return "piper-nb-" + hex.EncodeToString(sum[:])[:16] + "-env"
}

// Observe polls each configured namespace's notebook StatefulSets for
// status and reports it via cfg.ReportStatus. Call once at
// startup as a long-running background goroutine (see piper.go's
// runtimeObserver wiring for the established pattern) — independent of any
// connection lifecycle.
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
	for _, ns := range d.cfg.Namespaces {
		d.observeNamespace(ctx, ns)
	}
}

func (d *Driver) observeNamespace(ctx context.Context, ns string) {
	selector := k8smanifest.ManagedSelector() + "," + k8smanifest.LabelWorkloadKind + "=notebook"
	items, err := d.cfg.Client.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return
	}
	for i := range items.Items {
		sts := &items.Items[i]
		name := sts.Annotations[k8smanifest.AnnotationWorkloadID]
		if name == "" {
			continue
		}
		projectID := sts.Annotations[k8smanifest.AnnotationProjectID]
		if projectID == "" {
			continue
		}
		status, reason := observedStatefulSetStatus(sts), ""
		if status == notebook.StatusStarting {
			if reason = k8smanifest.PodFailureReason(ctx, d.cfg.Client, ns, sts.Spec.Selector); reason != "" {
				status = notebook.StatusFailed
			}
		}
		if err := d.cfg.ReportStatus(projectID, name, notebook.StatusReport{Status: status, Reason: reason}); err != nil {
			if errors.Is(err, notebook.ErrNotFound) {
				slog.Debug("k8sdriver: notebook workload has no notebook row", "project_id", projectID, "name", name, "namespace", ns, "statefulset", sts.Name)
				continue
			}
			slog.Warn("k8sdriver: report status failed", "name", name, "status", status, "err", err)
		}
	}
}

func observedStatefulSetStatus(sts *appsv1.StatefulSet) string {
	desired := int32(1)
	if sts.Spec.Replicas != nil {
		desired = *sts.Spec.Replicas
	}
	if desired == 0 {
		return notebook.StatusStopped
	}
	for _, condition := range sts.Status.Conditions {
		if condition.Type == appsv1.StatefulSetConditionType("ReplicaFailure") && condition.Status == corev1.ConditionTrue {
			return notebook.StatusFailed
		}
	}
	if sts.Status.ReadyReplicas >= desired {
		return notebook.StatusRunning
	}
	return notebook.StatusStarting
}

func findVolumeNamespace(ctx context.Context, client kubernetes.Interface, namespaces []string, volumeID string) (string, error) {
	name := notebookPVCName(volumeID)
	for _, ns := range namespaces {
		if _, err := client.CoreV1().PersistentVolumeClaims(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
			return ns, nil
		} else if !k8serrors.IsNotFound(err) {
			return "", err
		}
	}
	return "", k8serrors.NewNotFound(corev1.Resource("persistentvolumeclaims"), name)
}

func (d *Driver) k8sLabels(kind, id string) map[string]string {
	return k8smanifest.WorkloadLabels(d.cfg.ClusterName, kind, id)
}

// notebookWorkloadMaxLen leaves room for the "-<revision-hash>" suffix (up to
// 11 chars) the StatefulSet controller appends to form the ControllerRevision
// name, which also becomes the Pod's controller-revision-hash label value and
// must itself fit Kubernetes' 63-character label limit. Capping the
// StatefulSet name at 63 still let Pod creation fail with "must be no more
// than 63 characters" for long (project, notebook) pairs.
const notebookWorkloadMaxLen = 63 - 11

// notebookWorkloadName sanitizes the fully-joined string (not each fragment
// independently) and caps it at notebookWorkloadMaxLen, hash-suffixing
// truncated names so distinct long pairs don't collide.
func notebookWorkloadName(projectID, name string) string {
	return k8smanifest.SafeNameMax("piper-nb-"+projectID+"-"+name, notebookWorkloadMaxLen)
}

func notebookPVCName(volumeID string) string {
	clean := strings.ReplaceAll(volumeID, "-", "")
	if len(clean) > 12 {
		clean = clean[:12]
	}
	return "piper-nb-vol-" + clean
}

// resolveImage returns the image to use for the notebook container.
// Priority: spec.k8s.image > pod_template notebook container image.
func resolveImage(driverImage string, tpl corev1.PodTemplateSpec) string {
	if driverImage != "" {
		return driverImage
	}
	idx := containerIndex(tpl.Spec.Containers, "notebook")
	if idx >= 0 && tpl.Spec.Containers[idx].Image != "" {
		return tpl.Spec.Containers[idx].Image
	}
	return ""
}

func containerIndex(containers []corev1.Container, name string) int {
	for i, c := range containers {
		if c.Name == name {
			return i
		}
	}
	return -1
}

func volumeIndex(volumes []corev1.Volume, name string) int {
	for i, v := range volumes {
		if v.Name == name {
			return i
		}
	}
	return -1
}

func hasMountName(mounts []corev1.VolumeMount, name string) bool {
	for _, m := range mounts {
		if m.Name == name {
			return true
		}
	}
	return false
}

func hasVolumeName(volumes []corev1.Volume, name string) bool {
	return volumeIndex(volumes, name) >= 0
}

func notebookResourceRequirements(res manifest.ResourceSpec) (corev1.ResourceRequirements, error) {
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

var _ notebook.Driver = (*Driver)(nil)
