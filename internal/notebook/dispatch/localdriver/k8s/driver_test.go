package k8sdriver

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	k8stesting "k8s.io/client-go/testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
)

type statusReport struct {
	projectID, name, status, endpoint, reason string
}

func newTestDriver(t *testing.T, client kubernetes.Interface, observeInterval time.Duration) (*Driver, chan statusReport) {
	t.Helper()
	reports := make(chan statusReport, 16)
	d, err := New(Config{
		Namespaces:      []string{"nb-ns"},
		Client:          client,
		ObserveInterval: observeInterval,
		ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
			reports <- statusReport{projectID, name, r.Status, r.Endpoint, r.Reason}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d, reports
}

func testSpec(projectID, name string) notebook.Notebook {
	return notebook.Notebook{
		Metadata: manifest.ObjectMeta{ProjectID: projectID, Name: name},
		Spec: notebook.NotebookSpec{
			Driver: manifest.NotebookDriverSpec{
				K8s: &manifest.DriverK8sSpec{Image: "jupyter/base:latest", Namespace: "nb-ns"},
			},
			Volume: &notebook.VolumeSpec{Size: "1Gi"},
		},
	}
}

func awaitReport(t *testing.T, reports chan statusReport) statusReport {
	t.Helper()
	select {
	case r := <-reports:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for status report")
		return statusReport{}
	}
}

func expectNoReport(t *testing.T, reports chan statusReport, within time.Duration) {
	t.Helper()
	select {
	case r := <-reports:
		t.Fatalf("unexpected report: %+v", r)
	case <-time.After(within):
	}
}

func TestNotebookWorkloadNameLeavesRoomForControllerRevisionHash(t *testing.T) {
	// The exact QA repro: the StatefulSet name fit in 63 chars, but the
	// ControllerRevision name (StatefulSet name + "-" + 10-char hash) did not.
	repro := notebookWorkloadName("qa-history-cascade-test", "qa-cascade-history-nb")
	if len(repro)+11 > 63 {
		t.Fatalf("name %q (%d chars) + revision hash suffix exceeds 63", repro, len(repro))
	}
	long := notebookWorkloadName(
		"qa-history-cascade-test-with-a-very-long-project-identifier",
		"qa-cascade-history-nb-with-a-very-long-notebook-name",
	)
	if len(long) > notebookWorkloadMaxLen {
		t.Fatalf("notebookWorkloadName produced a %d-char name (limit %d): %q", len(long), notebookWorkloadMaxLen, long)
	}
}

func TestNotebookWorkloadNameTruncationStaysUnique(t *testing.T) {
	project := "qa-history-cascade-test-with-a-very-long-project-identifier"
	a := notebookWorkloadName(project, "notebook-a")
	b := notebookWorkloadName(project, "notebook-b")
	if a == b {
		t.Fatalf("distinct notebooks collided on workload name %q", a)
	}
	if short := notebookWorkloadName("proj", "nb"); short != "piper-nb-proj-nb" {
		t.Fatalf("short name changed: %q", short)
	}
}

func TestNewRejectsMissingConfig(t *testing.T) {
	base := Config{
		Namespaces:   []string{"ns"},
		Client:       fake.NewSimpleClientset(),
		ReportStatus: func(string, string, notebook.StatusReport) error { return nil },
	}
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"client", func(c *Config) { c.Client = nil }},
		{"namespaces", func(c *Config) { c.Namespaces = nil }},
		{"report status", func(c *Config) { c.ReportStatus = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mut(&cfg)
			if _, err := New(cfg); err == nil {
				t.Fatalf("expected error when %s missing", tc.name)
			}
		})
	}
}

func TestProvisionVolumeCreatesPVC(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	vol := &notebook.NotebookVolume{ID: "vol-1"}
	if err := d.ProvisionVolume(context.Background(), vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if vol.WorkDir != notebook.ContainerWorkDir {
		t.Fatalf("WorkDir = %q, want %q", vol.WorkDir, notebook.ContainerWorkDir)
	}
	pvc, err := client.CoreV1().PersistentVolumeClaims("nb-ns").Get(context.Background(), notebookPVCName("vol-1"), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pvc: %v", err)
	}
	if pvc.Annotations["piper.io/volume-id"] != "vol-1" {
		t.Fatalf("pvc annotations = %v", pvc.Annotations)
	}
}

func TestProvisionVolumeRejectsDisallowedNamespace(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	spec := testSpec("proj", "nb")
	spec.Spec.Driver.K8s.Namespace = "other-ns"
	vol := &notebook.NotebookVolume{ID: "vol-1"}
	if err := d.ProvisionVolume(context.Background(), vol, spec); err == nil {
		t.Fatal("expected error for disallowed namespace")
	}
}

func TestValidateSpecChecksNamespaceAllowList(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)
	spec := testSpec("proj", "nb")
	if err := d.ValidateSpec(spec); err != nil {
		t.Fatalf("allowed namespace rejected: %v", err)
	}
	spec.Spec.Driver.K8s.Namespace = "notebooks"
	err := d.ValidateSpec(spec)
	if err == nil || !strings.Contains(err.Error(), `"notebooks" is not allowed`) || !strings.Contains(err.Error(), "nb-ns") {
		t.Fatalf("err = %v, want a rejection naming the allowed namespaces", err)
	}
}

func TestDeprovisionVolumeDeletesPVC(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	vol := &notebook.NotebookVolume{ID: "vol-1"}
	if err := d.ProvisionVolume(context.Background(), vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if err := d.DeprovisionVolume(context.Background(), vol); err != nil {
		t.Fatalf("DeprovisionVolume: %v", err)
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("nb-ns").Get(context.Background(), notebookPVCName("vol-1"), metav1.GetOptions{}); err == nil {
		t.Fatal("expected pvc to be deleted")
	}
}

func TestStartCreatesStatefulSetAndService(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	srv, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if srv.Token == "" {
		t.Fatalf("unexpected server: %+v", srv)
	}
	wantEndpoint := "http://" + notebookWorkloadName("proj", "nb") + ".nb-ns.svc.cluster.local:8888"
	if srv.Endpoint != wantEndpoint {
		t.Fatalf("Endpoint = %q, want %q", srv.Endpoint, wantEndpoint)
	}

	name := notebookWorkloadName("proj", "nb")
	sts, err := client.AppsV1().StatefulSets("nb-ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get statefulset: %v", err)
	}
	if sts.Annotations["piper.io/project-id"] != "proj" {
		t.Fatalf("statefulset annotations = %v", sts.Annotations)
	}
	if _, err := client.CoreV1().Services("nb-ns").Get(context.Background(), name, metav1.GetOptions{}); err != nil {
		t.Fatalf("get service: %v", err)
	}
}

// Deleting a notebook must leave no workload objects behind (only its
// volume): the Service is owned by the StatefulSet, and Remove deletes the
// StatefulSet with background propagation.
func TestRemoveDeletesWorkloadButKeepsVolume(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	ctx := context.Background()

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if err := d.ProvisionVolume(ctx, vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if _, err := d.Start(ctx, testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	name := notebookWorkloadName("proj", "nb")
	svc, err := client.CoreV1().Services("nb-ns").Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	if len(svc.OwnerReferences) != 1 || svc.OwnerReferences[0].Kind != "StatefulSet" || svc.OwnerReferences[0].Name != name {
		t.Fatalf("service ownerReferences = %+v, want the StatefulSet", svc.OwnerReferences)
	}

	if err := d.Remove(ctx, &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := client.AppsV1().StatefulSets("nb-ns").Get(ctx, name, metav1.GetOptions{}); err == nil {
		t.Fatal("statefulset still exists after Remove")
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("nb-ns").Get(ctx, notebookPVCName("vol-1"), metav1.GetOptions{}); err != nil {
		t.Fatalf("volume must survive Remove: %v", err)
	}
	for _, action := range client.Actions() {
		if da, ok := action.(k8stesting.DeleteAction); ok && action.GetResource().Resource == "statefulsets" {
			if p := da.GetDeleteOptions().PropagationPolicy; p == nil || *p != metav1.DeletePropagationBackground {
				t.Fatalf("statefulset delete PropagationPolicy = %v, want Background", p)
			}
		}
	}
	// Removing an already-removed notebook is a no-op.
	if err := d.Remove(ctx, &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
}

func TestStartRejectsMissingImage(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	spec := testSpec("proj", "nb")
	spec.Spec.Driver.K8s.Image = ""
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if _, err := d.Start(context.Background(), spec, vol, ""); err == nil {
		t.Fatal("expected error for missing image")
	}
}

// ValidateSpec is the k8s runtime's only notebook gate: placement.runtime,
// an image in driver.k8s or on the pod_template's notebook container, and an
// allowed namespace. ValidateNewVolume needs volume.size.
func TestValidateSpecIsTheK8sGate(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)

	spec := testSpec("proj", "nb")
	spec.Spec.Driver.Placement.Runtime = "k8s"
	if err := d.ValidateSpec(spec); err != nil {
		t.Fatalf("k8s placement rejected: %v", err)
	}
	spec.Spec.Driver.Placement.Runtime = "docker"
	if err := d.ValidateSpec(spec); err == nil || !strings.Contains(err.Error(), "placement.runtime") {
		t.Fatalf("docker placement: err = %v, want placement rejection", err)
	}

	spec = testSpec("proj", "nb")
	spec.Spec.Driver.K8s.Image = ""
	if err := d.ValidateSpec(spec); err == nil || !strings.Contains(err.Error(), "image") {
		t.Fatalf("no image: err = %v, want image required", err)
	}
	spec.Spec.Driver.K8s.PodTemplate.Spec.Containers = []corev1.Container{{Name: "notebook", Image: "jupyter/pod:latest"}}
	if err := d.ValidateSpec(spec); err != nil {
		t.Fatalf("pod_template image rejected: %v", err)
	}
	spec.Spec.Driver.K8s = nil
	if err := d.ValidateSpec(spec); err == nil {
		t.Fatal("no k8s block accepted")
	}

	spec = testSpec("proj", "nb")
	if err := d.ValidateNewVolume(spec); err != nil {
		t.Fatalf("ValidateNewVolume: %v", err)
	}
	spec.Spec.Volume = nil
	if err := d.ValidateNewVolume(spec); err == nil || !strings.Contains(err.Error(), "volume.size") {
		t.Fatalf("no size: err = %v, want volume.size required", err)
	}
	spec.Spec.Volume = &notebook.VolumeSpec{Size: "lots"}
	if err := d.ValidateNewVolume(spec); err == nil {
		t.Fatal("unparsable volume.size accepted")
	}
}

func TestStopScalesReplicasToZero(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := d.Stop(context.Background(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	name := notebookWorkloadName("proj", "nb")
	sts, err := client.AppsV1().StatefulSets("nb-ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get statefulset: %v", err)
	}
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 0 {
		t.Fatalf("replicas = %v, want 0", sts.Spec.Replicas)
	}
}

func TestStopUnknownNotebookIsNotError(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)
	if err := d.Stop(context.Background(), &notebook.NotebookServer{ProjectID: "proj", Name: "missing"}); err != nil {
		t.Fatalf("Stop on unknown notebook: %v", err)
	}
}

func TestObserveReportsRunningOnceReady(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, 30*time.Millisecond)

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		d.Observe(ctx)
	}()
	t.Cleanup(func() { cancel(); wg.Wait() })

	// First tick observes desired=1, readyReplicas=0 -> starting.
	r := awaitReport(t, reports)
	if r.status != notebook.StatusStarting {
		t.Fatalf("status = %q, want starting", r.status)
	}

	// Simulate the pod becoming ready.
	name := notebookWorkloadName("proj", "nb")
	setReadyReplicas(t, client, "nb-ns", name, 1)

	r = awaitReport(t, reports)
	if r.status != notebook.StatusRunning {
		t.Fatalf("status = %q, want running", r.status)
	}
	if r.projectID != "proj" || r.name != "nb" {
		t.Fatalf("unexpected report target: %+v", r)
	}

	// No further report until status actually changes again.
	expectNoReport(t, reports, 150*time.Millisecond)
}

func TestObserveReportsFailedOnImagePullBackOff(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, 30*time.Millisecond)

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		d.Observe(ctx)
	}()
	t.Cleanup(func() { cancel(); wg.Wait() })

	// First tick observes desired=1, readyReplicas=0 -> starting.
	r := awaitReport(t, reports)
	if r.status != notebook.StatusStarting {
		t.Fatalf("status = %q, want starting", r.status)
	}

	// Simulate the pod being stuck pulling its image — ReadyReplicas never
	// moves, so observedStatefulSetStatus alone would report "starting"
	// forever; PodFailureReason must catch this and report "failed" with
	// kubelet's message as the reason.
	name := notebookWorkloadName("proj", "nb")
	sts, err := client.AppsV1().StatefulSets("nb-ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name + "-0", Namespace: "nb-ns", Labels: sts.Labels},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name: "notebook",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
					Reason: "ImagePullBackOff", Message: `Back-off pulling image "jupyter/missing:latest"`,
				}},
			}},
		},
	}
	if _, err := client.CoreV1().Pods("nb-ns").Create(context.Background(), pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	r = awaitReport(t, reports)
	if r.status != notebook.StatusFailed {
		t.Fatalf("status = %q, want failed", r.status)
	}
	if want := `container notebook: ImagePullBackOff: Back-off pulling image "jupyter/missing:latest"`; r.reason != want {
		t.Fatalf("reason = %q, want %q", r.reason, want)
	}
}

func setReadyReplicas(t *testing.T, client kubernetes.Interface, ns, name string, ready int32) {
	t.Helper()
	sts, err := client.AppsV1().StatefulSets(ns).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sts.Status.ReadyReplicas = ready
	if _, err := client.AppsV1().StatefulSets(ns).UpdateStatus(context.Background(), sts, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestObservedStatefulSetStatus(t *testing.T) {
	one := int32(1)
	zero := int32(0)
	cases := []struct {
		name string
		sts  *appsv1.StatefulSet
		want string
	}{
		{"stopped", &appsv1.StatefulSet{Spec: appsv1.StatefulSetSpec{Replicas: &zero}}, notebook.StatusStopped},
		{"starting", &appsv1.StatefulSet{Spec: appsv1.StatefulSetSpec{Replicas: &one}}, notebook.StatusStarting},
		{"running", &appsv1.StatefulSet{
			Spec:   appsv1.StatefulSetSpec{Replicas: &one},
			Status: appsv1.StatefulSetStatus{ReadyReplicas: 1},
		}, notebook.StatusRunning},
		{"failed", &appsv1.StatefulSet{
			Spec: appsv1.StatefulSetSpec{Replicas: &one},
			Status: appsv1.StatefulSetStatus{Conditions: []appsv1.StatefulSetCondition{
				{Type: "ReplicaFailure", Status: corev1.ConditionTrue},
			}},
		}, notebook.StatusFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := observedStatefulSetStatus(tc.sts); got != tc.want {
				t.Fatalf("observedStatefulSetStatus = %q, want %q", got, tc.want)
			}
		})
	}
}

// A run that is ready before the next tick looks to Observe just like the one
// before it. It must be reported anyway: its row says starting. That holds for
// a restart, for a new notebook of a deleted one's name, and when a tick saw
// the workload while no row existed.
func TestObserveReportsTheNextRunOfAName(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Hour)
	spec := testSpec("proj", "nb")
	nb := &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}
	vol := &notebook.NotebookVolume{ProjectID: "proj", ID: "vol-1"}
	if err := d.ProvisionVolume(ctx, vol, spec); err != nil {
		t.Fatal(err)
	}
	startReady := func() {
		t.Helper()
		if _, err := d.Start(ctx, spec, vol, ""); err != nil {
			t.Fatal(err)
		}
		sets := client.AppsV1().StatefulSets("nb-ns")
		list, err := sets.List(ctx, metav1.ListOptions{})
		if err != nil || len(list.Items) != 1 {
			t.Fatalf("statefulsets = %d, %v", len(list.Items), err)
		}
		list.Items[0].Status.ReadyReplicas = 1
		if _, err := sets.UpdateStatus(ctx, &list.Items[0], metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	wantRunning := func(run string) {
		t.Helper()
		d.observeOnce(ctx)
		if len(reports) != 1 {
			t.Fatalf("%s: %d reports, want running", run, len(reports))
		}
		if r := <-reports; r.status != notebook.StatusRunning {
			t.Fatalf("%s: status = %q, want running", run, r.status)
		}
	}

	startReady()
	wantRunning("first run")
	if err := d.Stop(ctx, nb); err != nil {
		t.Fatal(err)
	}
	startReady()
	wantRunning("restart")
	if err := d.Remove(ctx, nb); err != nil {
		t.Fatal(err)
	}

	startReady()
	report := d.cfg.ReportStatus
	d.cfg.ReportStatus = func(string, string, notebook.StatusReport) error { return notebook.ErrNotFound }
	d.observeOnce(ctx)
	d.cfg.ReportStatus = report
	wantRunning("new notebook")
}
