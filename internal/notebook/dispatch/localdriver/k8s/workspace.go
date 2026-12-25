package k8sdriver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/notebook"
)

const (
	// readerLifetime is how long a reader pod serves reads before Kubernetes
	// removes it. Start and DeprovisionVolume remove it earlier.
	readerLifetime = 15 * time.Minute
	// readerWait bounds the wait for a reader pod, its image pull included.
	readerWait = time.Minute
)

// WorkspaceReader implements notebook.WorkspaceReader for K8s notebook volumes
// by exec'ing (kubectl-exec equivalent, via client-go's remotecommand) into the
// pod that mounts the volume: the notebook's own, or, when no notebook uses the
// volume, a reader pod started for it.
type WorkspaceReader struct {
	Client kubernetes.Interface
	// RestConfig is required to build the SPDY executor remotecommand uses;
	// kubernetes.Interface alone cannot construct pod exec streams.
	RestConfig *rest.Config
	Namespaces []string
	// ReaderImage is the piper image, which has the shell tools the reads use.
	ReaderImage     string
	ImagePullPolicy string
}

// mountingPod is the container that has a volume mounted.
type mountingPod struct{ namespace, name, container string }

var _ notebook.WorkspaceReader = (*WorkspaceReader)(nil)

func (w *WorkspaceReader) Stat(ctx context.Context, vol *notebook.NotebookVolume, p string) (bool, int64, error) {
	pod, err := w.resolvePod(ctx, vol)
	if err != nil {
		return false, 0, err
	}
	full, err := containerPath(vol, p)
	if err != nil {
		return false, 0, err
	}
	script := `p="$1"; if [ -d "$p" ]; then echo DIR; elif [ -f "$p" ]; then wc -c < "$p"; else exit 2; fi`
	var stdout, stderr bytes.Buffer
	if err := w.exec(ctx, pod, []string{"sh", "-c", script, "sh", full}, nil, &stdout, &stderr); err != nil {
		return false, 0, fmt.Errorf("k8sdriver: stat %s: %s: %w", p, strings.TrimSpace(stderr.String()), err)
	}
	out := strings.TrimSpace(stdout.String())
	if out == "DIR" {
		return true, 0, nil
	}
	size, convErr := strconv.ParseInt(out, 10, 64)
	if convErr != nil {
		return false, 0, fmt.Errorf("k8sdriver: stat %s: unexpected output %q", p, out)
	}
	return false, size, nil
}

func (w *WorkspaceReader) Open(ctx context.Context, vol *notebook.NotebookVolume, p string) (io.ReadCloser, error) {
	pod, err := w.resolvePod(ctx, vol)
	if err != nil {
		return nil, err
	}
	full, err := containerPath(vol, p)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		var stderr bytes.Buffer
		if err := w.exec(ctx, pod, []string{"cat", full}, nil, pw, &stderr); err != nil {
			_ = pw.CloseWithError(fmt.Errorf("k8sdriver: open %s: %s: %w", p, strings.TrimSpace(stderr.String()), err))
			return
		}
		_ = pw.Close()
	}()
	return pr, nil
}

func (w *WorkspaceReader) ListFiles(ctx context.Context, vol *notebook.NotebookVolume, p string) ([]notebook.WorkspaceFile, error) {
	pod, err := w.resolvePod(ctx, vol)
	if err != nil {
		return nil, err
	}
	full, err := containerPath(vol, p)
	if err != nil {
		return nil, err
	}
	script := `p="$1"; find "$p" -type f -exec wc -c {} \;`
	var stdout, stderr bytes.Buffer
	if err := w.exec(ctx, pod, []string{"sh", "-c", script, "sh", full}, nil, &stdout, &stderr); err != nil {
		return nil, fmt.Errorf("k8sdriver: list %s: %s: %w", p, strings.TrimSpace(stderr.String()), err)
	}
	var files []notebook.WorkspaceFile
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, " ", 2)
		if len(fields) != 2 {
			continue
		}
		size, err := strconv.ParseInt(strings.TrimSpace(fields[0]), 10, 64)
		if err != nil {
			continue
		}
		foundPath := strings.TrimSpace(fields[1])
		rel := strings.TrimPrefix(foundPath, full+"/")
		files = append(files, notebook.WorkspaceFile{Rel: rel, Size: size})
	}
	return files, nil
}

// resolvePod finds the running notebook that has vol mounted, via the
// piper.io/volume-id annotation Start stamps on the StatefulSet, or else the
// volume's reader pod.
func (w *WorkspaceReader) resolvePod(ctx context.Context, vol *notebook.NotebookVolume) (mountingPod, error) {
	selector := k8smanifest.ManagedSelector() + "," + k8smanifest.LabelWorkloadKind + "=notebook"
	var stopped *corev1.PodSpec // the notebook that last used vol
	starting := false
	for _, ns := range w.Namespaces {
		items, err := w.Client.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return mountingPod{}, fmt.Errorf("k8sdriver: list statefulsets in %s: %w", ns, err)
		}
		for i := range items.Items {
			sts := &items.Items[i]
			switch {
			case sts.Annotations[k8smanifest.AnnotationVolumeID] != vol.ID:
			case sts.Spec.Replicas != nil && *sts.Spec.Replicas == 0:
				stopped = &sts.Spec.Template.Spec
			case sts.Status.ReadyReplicas > 0:
				return mountingPod{namespace: ns, name: sts.Name + "-0", container: "notebook"}, nil
			default:
				starting = true
			}
		}
	}
	if starting {
		return mountingPod{}, fmt.Errorf("k8sdriver: the notebook using volume %q is not ready; wait until it runs, or stop it", vol.ID)
	}
	return w.readerPod(ctx, vol, stopped)
}

// readerPod returns the volume's reader pod once it runs, starting it when
// there is none. A reader whose time ends meanwhile is replaced.
func (w *WorkspaceReader) readerPod(ctx context.Context, vol *notebook.NotebookVolume, notebookPod *corev1.PodSpec) (mountingPod, error) {
	ns, err := findVolumeNamespace(ctx, w.Client, w.Namespaces, vol.ID)
	if err != nil {
		return mountingPod{}, fmt.Errorf("k8sdriver: find volume %q: %w", vol.ID, err)
	}
	job := w.readerJob(ns, vol, notebookPod)
	byJob := &metav1.LabelSelector{MatchLabels: map[string]string{batchv1.JobNameLabel: job.Name}}
	var found mountingPod
	err = wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, readerWait, true, func(ctx context.Context) (bool, error) {
		if _, err := w.Client.BatchV1().Jobs(ns).Create(ctx, job, metav1.CreateOptions{}); err != nil && !k8serrors.IsAlreadyExists(err) {
			return false, err
		}
		pods, err := w.Client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: metav1.FormatLabelSelector(byJob)})
		if err != nil {
			return false, err
		}
		for _, pod := range pods.Items {
			if pod.DeletionTimestamp == nil && pod.Status.Phase == corev1.PodRunning {
				found = mountingPod{namespace: ns, name: pod.Name, container: "reader"}
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil {
		if reason := k8smanifest.PodFailureReason(ctx, w.Client, ns, byJob); reason != "" {
			err = errors.New(reason)
		}
		return mountingPod{}, fmt.Errorf("k8sdriver: start a pod to read volume %q: %w", vol.ID, err)
	}
	return found, nil
}

// readerJob is a pod that only holds vol mounted, read-only. It runs where the
// stopped notebook could, since a local volume is on that node. Root with
// CAP_DAC_OVERRIDE alone reads files of whatever user the notebook image has.
func (w *WorkspaceReader) readerJob(ns string, vol *notebook.NotebookVolume, notebookPod *corev1.PodSpec) *batchv1.Job {
	mountPath := vol.WorkDir
	if mountPath == "" {
		mountPath = notebook.ContainerWorkDir
	}
	labels := k8smanifest.WorkloadLabels("", "notebook-volume-reader", vol.ID)
	pod := corev1.PodSpec{
		RestartPolicy:                 corev1.RestartPolicyNever,
		TerminationGracePeriodSeconds: new(int64(1)),
		AutomountServiceAccountToken:  new(false),
		Containers: []corev1.Container{{
			Name:            "reader",
			Image:           w.ReaderImage,
			ImagePullPolicy: corev1.PullPolicy(w.ImagePullPolicy),
			Command:         []string{"sleep", strconv.Itoa(int(readerLifetime.Seconds()))},
			SecurityContext: &corev1.SecurityContext{
				RunAsUser:                new(int64(0)),
				AllowPrivilegeEscalation: new(false),
				ReadOnlyRootFilesystem:   new(true),
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"DAC_OVERRIDE"}},
			},
			VolumeMounts: []corev1.VolumeMount{{Name: piperDataVolume, MountPath: mountPath, ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{{Name: piperDataVolume, VolumeSource: corev1.VolumeSource{
			PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: notebookPVCName(vol.ID)},
		}}},
	}
	if notebookPod != nil {
		pod.NodeSelector = notebookPod.NodeSelector
		pod.Tolerations = notebookPod.Tolerations
		pod.ImagePullSecrets = notebookPod.ImagePullSecrets
	}
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: readerJobName(vol.ID), Namespace: ns, Labels: labels},
		Spec: batchv1.JobSpec{
			BackoffLimit:            new(int32(0)),
			TTLSecondsAfterFinished: new(int32(0)),
			Template:                corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: pod},
		},
	}
}

func readerJobName(volumeID string) string {
	return strings.Replace(notebookPVCName(volumeID), "piper-nb-vol-", "piper-nb-reader-", 1)
}

// deleteReader removes the volume's reader pod, if any, so that it does not
// hold the volume.
func deleteReader(ctx context.Context, client kubernetes.Interface, ns, volumeID string) error {
	background := metav1.DeletePropagationBackground
	err := client.BatchV1().Jobs(ns).Delete(ctx, readerJobName(volumeID), metav1.DeleteOptions{PropagationPolicy: &background})
	if err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("k8sdriver: delete volume reader: %w", err)
	}
	return nil
}

func (w *WorkspaceReader) exec(ctx context.Context, pod mountingPod, command []string, stdin io.Reader, stdout, stderr io.Writer) error {
	req := w.Client.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(pod.namespace).
		Name(pod.name).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: pod.container,
			Command:   command,
			Stdin:     stdin != nil,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(w.RestConfig, "POST", req.URL())
	if err != nil {
		return err
	}
	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr})
}

// containerPath resolves p (relative to the notebook's workspace root) to
// an absolute path inside the notebook container, using the POSIX join
// rules of the container's filesystem regardless of Piper's own host OS.
func containerPath(vol *notebook.NotebookVolume, p string) (string, error) {
	clean, err := notebook.CleanWorkspacePath(p)
	if err != nil {
		return "", err
	}
	base := vol.WorkDir
	if base == "" {
		base = notebook.ContainerWorkDir
	}
	return path.Join(base, clean), nil
}
