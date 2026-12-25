package k8sdriver

import (
	"context"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/notebook"
)

const readVolumeID = "3d0aca1a-4767-4924-a32c-382281eaef4a"

func notebookSet(name string, replicas, ready int32) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "nb-ns", Labels: k8smanifest.WorkloadLabels("", "notebook", name),
			Annotations: map[string]string{k8smanifest.AnnotationVolumeID: readVolumeID},
		},
		Spec: appsv1.StatefulSetSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			NodeSelector: map[string]string{"disk": "local"},
			Tolerations:  []corev1.Toleration{{Key: "gpu", Operator: corev1.TolerationOpExists}},
		}}},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: ready},
	}
}

// readerFixture is a cluster with the volume's PVC, whose Jobs get a running pod.
func readerFixture(objs ...runtime.Object) (*fake.Clientset, *WorkspaceReader) {
	client := fake.NewSimpleClientset(append(objs, &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: notebookPVCName(readVolumeID), Namespace: "nb-ns"},
	})...)
	client.PrependReactor("create", "jobs", func(a k8stesting.Action) (bool, runtime.Object, error) {
		job := a.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
		_ = client.Tracker().Add(&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: job.Name + "-x", Namespace: job.Namespace, Labels: map[string]string{batchv1.JobNameLabel: job.Name}},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning},
		})
		return false, nil, nil
	})
	return client, &WorkspaceReader{Client: client, Namespaces: []string{"other", "nb-ns"}, ReaderImage: "piper:test"}
}

func TestResolvePodUsesTheRunningNotebook(t *testing.T) {
	// "old" used the volume before and is stopped; it must not hide "new".
	client, r := readerFixture(notebookSet("old", 0, 0), notebookSet("zz-new", 1, 1))
	pod, err := r.resolvePod(context.Background(), &notebook.NotebookVolume{ID: readVolumeID})
	if err != nil || pod != (mountingPod{"nb-ns", "zz-new-0", "notebook"}) {
		t.Fatalf("resolvePod = %+v, %v", pod, err)
	}
	if jobs, _ := client.BatchV1().Jobs("nb-ns").List(context.Background(), metav1.ListOptions{}); len(jobs.Items) != 0 {
		t.Fatalf("started a reader beside a running notebook: %d", len(jobs.Items))
	}
}

func TestResolvePodRefusesWhileTheNotebookStarts(t *testing.T) {
	client, r := readerFixture(notebookSet("nb", 1, 0))
	_, err := r.resolvePod(context.Background(), &notebook.NotebookVolume{ID: readVolumeID})
	if err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("err = %v, want not ready", err)
	}
	if jobs, _ := client.BatchV1().Jobs("nb-ns").List(context.Background(), metav1.ListOptions{}); len(jobs.Items) != 0 {
		t.Fatal("a reader would hold the volume the notebook is waiting for")
	}
}

func TestResolvePodStartsAReaderForAStoppedNotebook(t *testing.T) {
	ctx := context.Background()
	client, r := readerFixture(notebookSet("nb", 0, 0))
	vol := &notebook.NotebookVolume{ID: readVolumeID, WorkDir: notebook.ContainerWorkDir}
	for range 2 { // the second read uses the same pod
		pod, err := r.resolvePod(ctx, vol)
		if err != nil || pod != (mountingPod{"nb-ns", "piper-nb-reader-3d0aca1a4767-x", "reader"}) {
			t.Fatalf("resolvePod = %+v, %v", pod, err)
		}
	}
	job, err := client.BatchV1().Jobs("nb-ns").Get(ctx, readerJobName(readVolumeID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := job.Spec.Template.Spec
	mount := spec.Containers[0].VolumeMounts[0]
	if !mount.ReadOnly || mount.MountPath != notebook.ContainerWorkDir || spec.Volumes[0].PersistentVolumeClaim.ClaimName != notebookPVCName(readVolumeID) {
		t.Fatalf("mount = %+v, volumes = %+v", mount, spec.Volumes)
	}
	if spec.NodeSelector["disk"] != "local" || len(spec.Tolerations) != 1 {
		t.Fatalf("the reader cannot run where the notebook did: %+v", spec)
	}
	if job.Spec.TTLSecondsAfterFinished == nil {
		t.Fatal("nothing would remove the Job")
	}
}

func TestStartAndDeprovisionRemoveTheReader(t *testing.T) {
	ctx := context.Background()
	vol := &notebook.NotebookVolume{ID: readVolumeID, WorkDir: notebook.ContainerWorkDir}
	for name, act := range map[string]func(*Driver) error{
		"start": func(d *Driver) error {
			_, err := d.Start(ctx, testSpec("proj", "nb"), vol, "")
			return err
		},
		"deprovision": func(d *Driver) error { return d.DeprovisionVolume(ctx, vol) },
	} {
		client, r := readerFixture()
		if _, err := r.resolvePod(ctx, vol); err != nil {
			t.Fatal(err)
		}
		d, _ := newTestDriver(t, client, time.Second)
		if err := act(d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := client.BatchV1().Jobs("nb-ns").Get(ctx, readerJobName(readVolumeID), metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
			t.Fatalf("%s left the reader: %v", name, err)
		}
	}
}
