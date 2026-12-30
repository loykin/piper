package k8sdriver

import (
	"context"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
)

type statusReport struct {
	projectID, name, status, reason string
}

func newTestDriver(t *testing.T, client kubernetes.Interface, observeInterval time.Duration) (*Driver, chan statusReport) {
	t.Helper()
	reports := make(chan statusReport, 16)
	d, err := New(Config{
		Namespaces:      []string{"nb-ns"},
		Client:          client,
		ObserveInterval: observeInterval,
		ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
			reports <- statusReport{projectID, name, r.Status, r.Reason}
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
	client.PrependReactor("create", "services", func(a k8stesting.Action) (bool, runtime.Object, error) {
		svc := a.(k8stesting.CreateAction).GetObject().(*corev1.Service)
		if svc.Spec.ClusterIP == "" {
			svc.Spec.ClusterIP = "10.43.0.7" // as the cluster does
		}
		return false, nil, nil
	})
	d, _ := newTestDriver(t, client, time.Second)

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	srv, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if srv.Token == "" {
		t.Fatalf("unexpected server: %+v", srv)
	}
	wantEndpoint := "http://10.43.0.7:8888" // of this start's Service, not a name that may resolve to the last one's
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

// The pod is ready, and so the notebook running, when Jupyter's port is open:
// after the prepare steps. A startup probe would kill a long prepare.
func TestNotebookIsReadyWhenJupyterListens(t *testing.T) {
	own := &corev1.Probe{PeriodSeconds: 30}
	for _, probe := range []*corev1.Probe{nil, own} {
		client := fake.NewSimpleClientset()
		client.PrependReactor("create", "services", func(a k8stesting.Action) (bool, runtime.Object, error) {
			a.(k8stesting.CreateAction).GetObject().(*corev1.Service).Spec.ClusterIP = "10.43.0.7"
			return false, nil, nil
		})
		d, _ := newTestDriver(t, client, time.Second)
		spec := testSpec("proj", "nb")
		spec.Spec.Driver.K8s.PodTemplate.Spec.Containers = []corev1.Container{{Name: "notebook", ReadinessProbe: probe}}
		spec.Spec.Driver.K8s.ImagePullPolicy = "Always"
		if _, err := d.Start(t.Context(), spec, &notebook.NotebookVolume{ID: "vol-1"}, ""); err != nil {
			t.Fatal(err)
		}
		sts, err := client.AppsV1().StatefulSets("nb-ns").Get(t.Context(), notebookWorkloadName("proj", "nb"), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		c := sts.Spec.Template.Spec.Containers[0]
		if c.ImagePullPolicy != corev1.PullAlways {
			t.Fatalf("pull policy = %q, want the manifest's", c.ImagePullPolicy)
		}
		if c.StartupProbe != nil || c.LivenessProbe != nil || c.ReadinessProbe == nil {
			t.Fatalf("probes: startup=%v liveness=%v readiness=%v", c.StartupProbe, c.LivenessProbe, c.ReadinessProbe)
		}
		if probe != nil {
			if c.ReadinessProbe.PeriodSeconds != 30 {
				t.Fatalf("the pod_template's probe was replaced: %v", c.ReadinessProbe)
			}
		} else if c.ReadinessProbe.TCPSocket == nil || c.ReadinessProbe.TCPSocket.Port.IntValue() != 8888 {
			t.Fatalf("readiness probe = %v, want port 8888 open", c.ReadinessProbe)
		}
	}
}

// A stop leaves no workload objects behind, only the volume.
func TestStopDeletesWorkloadButKeepsVolume(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Second)
	ctx := context.Background()

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if err := d.ProvisionVolume(ctx, vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if _, err := d.Start(ctx, testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	name := notebookWorkloadName("proj", "nb")
	for range 2 { // stopping it again is a no-op
		if err := d.Stop(ctx, &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if r := <-reports; r.status != notebook.StatusStopped {
			t.Fatalf("status = %q, want stopped", r.status)
		}
	}
	if _, err := client.AppsV1().StatefulSets("nb-ns").Get(ctx, name, metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		t.Fatalf("statefulset after Stop: %v", err)
	}
	if _, err := client.CoreV1().Services("nb-ns").Get(ctx, name, metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		t.Fatalf("service after Stop: %v", err)
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("nb-ns").Get(ctx, notebookPVCName("vol-1"), metav1.GetOptions{}); err != nil {
		t.Fatalf("volume must survive Stop: %v", err)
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

	ctx := context.Background()
	d.observeOnce(ctx)

	// First tick observes desired=1, readyReplicas=0 -> starting.
	r := awaitReport(t, reports)
	if r.status != notebook.StatusStarting {
		t.Fatalf("status = %q, want starting", r.status)
	}

	// Simulate the pod becoming ready.
	name := notebookWorkloadName("proj", "nb")
	setReadyReplicas(t, client, "nb-ns", name, 1)
	d.observeOnce(ctx)

	r = awaitReport(t, reports)
	if r.status != notebook.StatusRunning {
		t.Fatalf("status = %q, want running", r.status)
	}
	if r.projectID != "proj" || r.name != "nb" {
		t.Fatalf("unexpected report target: %+v", r)
	}
}

func TestObserveReportsFailedOnImagePullBackOff(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, 30*time.Millisecond)

	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}
	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}

	ctx := context.Background()
	d.observeOnce(ctx)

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
	d.observeOnce(ctx)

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

// Every look is reported, so a run is seen whatever the one before it did.
func TestObserveReportsTheNextRunOfAName(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Hour)
	spec := testSpec("proj", "nb")
	vol := &notebook.NotebookVolume{ProjectID: "proj", ID: "vol-1"}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "crashing", Namespace: "nb-ns", Labels: d.k8sLabels("notebook", "nb")},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "notebook", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}},
		}}},
	}
	if _, err := client.CoreV1().Pods("nb-ns").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for run := range 2 {
		if _, err := d.Start(ctx, spec, vol, ""); err != nil {
			t.Fatal(err)
		}
		d.observeOnce(ctx)
		if r := <-reports; r.status != notebook.StatusFailed {
			t.Fatalf("run %d: status = %q, want failed", run, r.status)
		}
		if err := d.Stop(ctx, &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
			t.Fatal(err)
		}
		if r := <-reports; r.status != notebook.StatusStopped {
			t.Fatalf("run %d: status = %q, want stopped", run, r.status)
		}
		d.observeOnce(ctx)
		if len(reports) != 0 {
			t.Fatalf("run %d: reported after its stop: %+v", run, <-reports)
		}
	}
}

func TestNotebookStartsFromTheServersDefault(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "services", func(a k8stesting.Action) (bool, runtime.Object, error) {
		a.(k8stesting.CreateAction).GetObject().(*corev1.Service).Spec.ClusterIP = "10.43.0.7"
		return false, nil, nil
	})
	d, _ := newTestDriver(t, client, time.Second)
	d.cfg.PodTemplate.Spec.NodeSelector = map[string]string{"pool": "piper", "zone": "a"}
	spec := testSpec("proj", "nb")
	spec.Spec.Driver.K8s.PodTemplate.Spec.NodeSelector = map[string]string{"zone": "b"}
	if _, err := d.Start(t.Context(), spec, &notebook.NotebookVolume{ID: "vol-1"}, ""); err != nil {
		t.Fatal(err)
	}
	sts, err := client.AppsV1().StatefulSets("nb-ns").Get(t.Context(), notebookWorkloadName("proj", "nb"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := sts.Spec.Template.Spec.NodeSelector; got["pool"] != "piper" || got["zone"] != "b" {
		t.Errorf("nodeSelector = %v", got)
	}
}
