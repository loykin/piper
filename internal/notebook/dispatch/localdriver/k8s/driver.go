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
// to the target namespaces' cluster-internal service DNS (e.g. deployed as
// a pod in the same cluster it manages via runtime.k8s.in_cluster) —
// already an existing, supported deployment mode for runtime.type: k8s, not
// a new constraint introduced here.
package k8sdriver

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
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
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/manifest/k8s/reported"
	"github.com/loykin/piper/internal/notebook"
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
	// LogStore enables pod log streaming for running notebooks. Optional.
	LogStore logsink.Store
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
// detect StatefulSet readiness transitions and stream pod logs — there is
// no Recover: unlike docker/process's in-memory generation-counter state,
// StatefulSets/PVCs are external K8s objects Observe rediscovers on its own
// on every tick, so a restart needs no special reattachment step.
type Driver struct {
	cfg Config

	// observeMu keeps Stop and Remove out of an Observe tick, which would
	// otherwise report what it listed before them.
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

// Start creates (or updates) the notebook's StatefulSet and headless
// Service and returns immediately with status=starting — Manager never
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

	var podTemplate corev1.PodTemplateSpec
	if spec.Spec.Driver.K8s != nil {
		podTemplate = *spec.Spec.Driver.K8s.PodTemplate.DeepCopy()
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
	prepSteps := spec.Spec.Prepare.RunSteps()
	baseCommand := notebook.JupyterStartArgs(baseURL, token, notebook.ContainerWorkDir, 8888)
	if len(prepSteps) > 0 {
		script, err := notebook.BuildLaunchScript(nil, prepSteps, baseCommand, notebook.ContainerWorkDir)
		if err != nil {
			return nil, err
		}
		c.Command = []string{"/bin/sh"}
		c.Args = []string{"-lc", script}
	} else {
		c.Args = append(c.Args, baseCommand...)
	}
	c.Ports = []corev1.ContainerPort{{Name: "notebook", ContainerPort: 8888}}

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
	created, err := d.cfg.Client.AppsV1().StatefulSets(ns).Create(ctx, sts, metav1.CreateOptions{})
	if err == nil {
		sts = created
	} else {
		if !k8serrors.IsAlreadyExists(err) {
			return nil, fmt.Errorf("k8sdriver: create statefulset: %w", err)
		}
		if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			existing, err := d.cfg.Client.AppsV1().StatefulSets(ns).Get(ctx, resourceName, metav1.GetOptions{})
			if err != nil {
				return err
			}
			existing.Spec.Replicas = sts.Spec.Replicas
			existing.Spec.Template = sts.Spec.Template
			if existing.Annotations == nil {
				existing.Annotations = make(map[string]string)
			}
			existing.Annotations[k8smanifest.AnnotationProjectID] = projectID
			existing.Annotations[k8smanifest.AnnotationVolumeID] = vol.ID
			updated, err := d.cfg.Client.AppsV1().StatefulSets(ns).Update(ctx, existing, metav1.UpdateOptions{})
			if err == nil {
				sts = updated
			}
			return err
		}); err != nil {
			return nil, fmt.Errorf("k8sdriver: update statefulset: %w", err)
		}
	}

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name: resourceName, Namespace: ns, Labels: labels,
			// Owned by the StatefulSet (the same ownerReferences cascade
			// Kubeflow gets from its Notebook CR, without a CRD): deleting
			// the StatefulSet lets GC remove the Service too.
			OwnerReferences: []metav1.OwnerReference{statefulSetOwner(sts)},
		},
		Spec: corev1.ServiceSpec{
			Selector:  labels,
			ClusterIP: "None",
			Ports:     []corev1.ServicePort{{Name: "notebook", Port: 8888}},
		},
	}
	if _, err := d.cfg.Client.CoreV1().Services(ns).Create(ctx, svc, metav1.CreateOptions{}); err != nil && !k8serrors.IsAlreadyExists(err) {
		return nil, fmt.Errorf("k8sdriver: create service: %w", err)
	}

	// Plain, directly reachable URL — no tunnel:// scheme. Requires Piper to
	// have cluster-internal network reachability to ns (see package doc).
	endpoint := fmt.Sprintf("http://%s.%s.svc.cluster.local:8888", resourceName, ns)
	return &notebook.NotebookServer{
		Token:    token,
		WorkDir:  workDir,
		Endpoint: endpoint,
	}, nil
}

// Stop scales the notebook's StatefulSet to zero replicas and cancels any
// active log stream. The final "stopped" status is reported asynchronously
// by Observe once ReadyReplicas reaches zero, matching Manager.Stop's
// contract (it only persists StatusStopping itself).
func (d *Driver) Stop(ctx context.Context, nb *notebook.NotebookServer) error {
	name := notebookWorkloadName(nb.ProjectID, nb.Name)
	d.observeMu.Lock()
	defer d.observeMu.Unlock()
	d.forget(notebookStatusKey(nb.ProjectID, nb.Name))

	ns, err := d.findNotebookNamespace(ctx, name)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := d.cfg.Client.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			if k8serrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		zero := int32(0)
		current.Spec.Replicas = &zero
		_, err = d.cfg.Client.AppsV1().StatefulSets(ns).Update(ctx, current, metav1.UpdateOptions{})
		return err
	})
}

// forget ends what the driver remembers of a run, so the next run of this name
// reports its own status.
func (d *Driver) forget(key string) {
	d.reported.Forget(key)
	d.stopLogStream(key)
}

func (d *Driver) stopLogStream(key string) {
	d.logMu.Lock()
	defer d.logMu.Unlock()
	if cancel, ok := d.logCancels[key]; ok {
		cancel()
		delete(d.logCancels, key)
	}
}

// Remove deletes the notebook's StatefulSet with background propagation; its
// Pod and Service (owned by the StatefulSet) are garbage-collected with it.
// The PVC is never touched — volumes outlive the notebook until purged.
func (d *Driver) Remove(ctx context.Context, nb *notebook.NotebookServer) error {
	name := notebookWorkloadName(nb.ProjectID, nb.Name)
	d.observeMu.Lock()
	defer d.observeMu.Unlock()
	d.forget(notebookStatusKey(nb.ProjectID, nb.Name))

	ns, err := d.findNotebookNamespace(ctx, name)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	background := metav1.DeletePropagationBackground
	if err := d.cfg.Client.AppsV1().StatefulSets(ns).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &background}); err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("k8sdriver: delete statefulset: %w", err)
	}
	if err := d.cfg.Client.CoreV1().Secrets(ns).Delete(ctx, envSecretName(nb.ProjectID, nb.Name), metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("k8sdriver: delete env secret: %w", err)
	}
	return nil
}

// envSecretName is the Secret holding a notebook's credential env. Every
// Secret Piper creates starts with "piper-", which a user pod_template may not
// reference.
func envSecretName(projectID, name string) string {
	sum := sha256.Sum256([]byte(projectID + "\x00" + name))
	return "piper-nb-" + hex.EncodeToString(sum[:])[:16] + "-env"
}

func statefulSetOwner(sts *appsv1.StatefulSet) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: "apps/v1",
		Kind:       "StatefulSet",
		Name:       sts.Name,
		UID:        sts.UID,
	}
}

// Observe polls each configured namespace's notebook StatefulSets for
// status transitions and reports changes via cfg.ReportStatus. Call once at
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
		key := notebookStatusKey(projectID, name)
		status, reason := observedStatefulSetStatus(sts), ""
		if status == notebook.StatusStarting {
			if reason = k8smanifest.PodFailureReason(ctx, d.cfg.Client, ns, sts.Spec.Selector); reason != "" {
				status = notebook.StatusFailed
			}
		}
		if status == "" || !d.statusChanged(key, status) {
			continue
		}
		if err := d.cfg.ReportStatus(projectID, name, notebook.StatusReport{Status: status, Reason: reason}); err != nil {
			if errors.Is(err, notebook.ErrNotFound) {
				// No row this tick; report again next tick in case one
				// appears (a new notebook reuses the name).
				d.reported.Forget(key)
				slog.Debug("k8sdriver: notebook workload has no notebook row", "project_id", projectID, "name", name, "namespace", ns, "statefulset", sts.Name)
				continue
			}
			slog.Warn("k8sdriver: report status failed", "name", name, "status", status, "err", err)
		}
		if status == notebook.StatusRunning {
			d.ensureNotebookLogStream(ctx, projectID, name, sts)
		} else {
			d.stopLogStream(key)
		}
	}
}

func (d *Driver) statusChanged(key, status string) bool { return d.reported.StatusChanged(key, status) }

// ensureNotebookLogStream starts a PodLogs stream for a running notebook if
// one is not already active. A no-op when LogStore is not configured.
func (d *Driver) ensureNotebookLogStream(ctx context.Context, projectID, name string, sts *appsv1.StatefulSet) {
	if d.cfg.LogStore == nil {
		return
	}
	key := notebookStatusKey(projectID, name)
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

	ns := sts.Namespace
	podName := sts.Name + "-0" // StatefulSet pod naming convention
	runID := "nb:" + name

	go func() {
		defer func() {
			d.logMu.Lock()
			if d.logGens[key] == gen {
				delete(d.logCancels, key)
			}
			d.logMu.Unlock()
		}()
		secrets, err := k8smanifest.SecretEnvValues(streamCtx, d.cfg.Client, ns, envSecretName(projectID, name))
		if err != nil {
			return
		}
		sink := logsink.NewRedactingSink(logsink.NewBufferedLogSink(projectID, d.cfg.LogStore), secrets)
		defer sink.Stop()
		req := d.cfg.Client.CoreV1().Pods(ns).GetLogs(podName, &corev1.PodLogOptions{Container: "notebook", Follow: true})
		rc, err := req.Stream(streamCtx)
		if err != nil {
			return
		}
		defer func() { _ = rc.Close() }()
		sc := bufio.NewScanner(rc)
		for sc.Scan() {
			sink.Append(runID, "runtime", logsink.StreamCombined, sc.Text(), time.Now())
		}
	}()
}

func observedStatefulSetStatus(sts *appsv1.StatefulSet) string {
	desired := int32(1)
	if sts.Spec.Replicas != nil {
		desired = *sts.Spec.Replicas
	}
	if desired == 0 && sts.Status.ReadyReplicas == 0 {
		return notebook.StatusStopped
	}
	for _, condition := range sts.Status.Conditions {
		if condition.Type == appsv1.StatefulSetConditionType("ReplicaFailure") && condition.Status == corev1.ConditionTrue {
			return notebook.StatusFailed
		}
	}
	if desired > 0 && sts.Status.ReadyReplicas >= desired {
		return notebook.StatusRunning
	}
	if desired > 0 {
		return notebook.StatusStarting
	}
	return ""
}

func (d *Driver) findNotebookNamespace(ctx context.Context, name string) (string, error) {
	for _, ns := range d.cfg.Namespaces {
		if _, err := d.cfg.Client.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
			return ns, nil
		} else if !k8serrors.IsNotFound(err) {
			return "", err
		}
	}
	return "", k8serrors.NewNotFound(appsv1.Resource("statefulsets"), name)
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

func notebookStatusKey(projectID, name string) string { return projectID + ":" + name }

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
