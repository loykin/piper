package k8sdriver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/proto"
)

type statusReport struct {
	projectID, name, deployment, status, reason string
}

// testConfig has the names of the serving instance.
func testConfig(client kubernetes.Interface) Config {
	return Config{
		Kind:         "serving",
		ObjectName:   func(projectID, name string) string { return projectID + "--" + name },
		SecretPrefix: "piper-svc-",
		Namespaces:   []string{"svc-ns"},
		Client:       client,
		ReportStatus: func(folderserver.Server, string, string) error { return nil },
	}
}

func newTestDriver(t *testing.T, client kubernetes.Interface, observeInterval time.Duration) (*Driver, chan statusReport) {
	t.Helper()
	reports := make(chan statusReport, 16)
	cfg := testConfig(client)
	cfg.ArtifactFetcherImage = "piper:test"
	cfg.ObserveInterval = observeInterval
	cfg.ReportStatus = func(s folderserver.Server, status, reason string) error {
		reports <- statusReport{s.ProjectID, s.Name, s.Deployment, status, reason}
		return nil
	}
	d, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d, reports
}

// testSpec has the fetch access.FetchFolders gives k8s: through the installation's
// /store with the project token.
func testSpec(projectID, name string) folderserver.Spec {
	return folderserver.Spec{
		ProjectID: projectID, Name: name,
		Folder: folderserver.Folder{Fetch: &folderserver.Fetch{
			Access: proto.Access{StorageURL: "http://piper.piper.svc:8080/store", Token: "ppt1.proj.mac"},
			Key:    "projects/proj/runs/run-1/fit/model",
		}},
		FolderEnv: "PIPER_MODEL_DIR", MountPath: "/piper/model",
		Command: []string{"serve"}, Port: 8080,
		Driver: manifest.ServiceDriverSpec{K8s: &manifest.ServiceK8sSpec{DriverK8sSpec: manifest.DriverK8sSpec{Image: "model-server:latest", Namespace: "svc-ns"}}},
	}
}

// testYAML is what Stop reads of testSpec's stored YAML.
const testYAML = "spec: {driver: {k8s: {namespace: svc-ns}}}"

var testServer = folderserver.Server{ProjectID: "proj", Name: "svc", YAML: testYAML}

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

func TestNewRejectsMissingConfig(t *testing.T) {
	base := testConfig(fake.NewSimpleClientset())
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"kind", func(c *Config) { c.Kind = "" }},
		{"object name", func(c *Config) { c.ObjectName = nil }},
		{"secret prefix", func(c *Config) { c.SecretPrefix = "" }},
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

func TestDeployCreatesDeploymentAndService(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	svc, err := d.Deploy(context.Background(), testSpec("proj", "svc"), nil)
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if svc.Namespace != "svc-ns" {
		t.Fatalf("placement = %+v", svc)
	}
	wantEndpoint := "http://" + "proj--svc" + ".svc-ns.svc.cluster.local:8080"
	if svc.Endpoint != wantEndpoint {
		t.Fatalf("Endpoint = %q, want %q", svc.Endpoint, wantEndpoint)
	}

	name := "proj--svc"
	dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	if dep.Annotations["piper.io/project-id"] != "proj" {
		t.Fatalf("deployment annotations = %v", dep.Annotations)
	}
	// Every model is fetched by the init container; there is no raw URI.
	if len(dep.Spec.Template.Spec.InitContainers) != 1 {
		t.Fatalf("expected the artifact-download init container, got %d", len(dep.Spec.Template.Spec.InitContainers))
	}
	if _, err := client.CoreV1().Services("svc-ns").Get(context.Background(), name, metav1.GetOptions{}); err != nil {
		t.Fatalf("get service: %v", err)
	}
}

// The model is fetched by the init container through /store with the
// project token (whatever the store backend): the access Secret is a file
// volume on the init container only, never env and never on the serving
// container.
func TestDeployFetchesThroughStoreWithAccessSecretOnInitOnly(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc"), nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}

	name := "proj--svc"
	dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	pod := dep.Spec.Template.Spec
	if len(pod.InitContainers) != 1 {
		t.Fatalf("expected an artifact-download init container, got %d", len(pod.InitContainers))
	}
	init := pod.InitContainers[0]
	if init.Image != "piper:test" {
		t.Fatalf("init container image = %q, want piper:test", init.Image)
	}
	wantArgs := []string{"internal", "artifact-download", "--access-file", "/piper-access/access.json", "--prefix", "projects/proj/runs/run-1/fit/model", "--destination", artifactDownloadDir}
	if strings.Join(init.Args, " ") != strings.Join(wantArgs, " ") {
		t.Fatalf("init args = %q, want %q", init.Args, wantArgs)
	}
	if len(init.Env) != 0 || len(init.EnvFrom) != 0 {
		t.Fatalf("init container env = %+v / %+v, want none", init.Env, init.EnvFrom)
	}
	if artifactDownloadDir == "/piper" || strings.HasPrefix(artifactDownloadDir, "/piper/") {
		t.Fatalf("artifact download mount %q collides with the /piper executable", artifactDownloadDir)
	}
	mounts := map[string]string{}
	for _, m := range init.VolumeMounts {
		mounts[m.Name] = m.MountPath
	}
	if mounts["model"] != artifactDownloadDir || mounts["piper-access"] != "/piper-access" || len(mounts) != 2 {
		t.Fatalf("init container mounts = %+v", init.VolumeMounts)
	}

	const secretName = "piper-svc-351e9e1e3a9811df-access"
	var secretVolume string
	for _, v := range pod.Volumes {
		if v.Secret != nil {
			if v.Secret.SecretName != secretName {
				t.Fatalf("secret volume %q names %q, want %q", v.Name, v.Secret.SecretName, secretName)
			}
			secretVolume = v.Name
		}
	}
	if secretVolume != "piper-access" {
		t.Fatalf("access secret volume = %q, want piper-access", secretVolume)
	}

	serving0 := pod.Containers[0]
	if len(serving0.VolumeMounts) != 1 || serving0.VolumeMounts[0].MountPath != "/piper/model" || serving0.VolumeMounts[0].Name != "model" {
		t.Fatalf("serving container mounts = %+v, want only the model at %s", serving0.VolumeMounts, "/piper/model")
	}
	for _, e := range serving0.Env {
		if e.ValueFrom != nil || strings.HasPrefix(e.Name, "PIPER_STORAGE") {
			t.Fatalf("serving container env %+v reaches store access", e)
		}
	}
	if len(serving0.EnvFrom) != 0 {
		t.Fatalf("serving container envFrom = %+v", serving0.EnvFrom)
	}

	secret, err := client.CoreV1().Secrets("svc-ns").Get(context.Background(), secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get access secret: %v", err)
	}
	var got proto.Access
	if err := json.Unmarshal(secret.Data["access.json"], &got); err != nil {
		t.Fatalf("access.json: %v", err)
	}
	if got != (proto.Access{StorageURL: "http://piper.piper.svc:8080/store", Token: "ppt1.proj.mac"}) || len(secret.Data) != 1 {
		t.Fatalf("access secret data = %q", secret.Data)
	}
}

func TestDeployRequiresArtifactFetcherImage(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, err := New(testConfig(client))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc"), nil); err == nil {
		t.Fatal("expected error when ArtifactFetcherImage is unset")
	}
}

func TestDeployRejectsFolderWithoutFetch(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)
	for _, folder := range []folderserver.Folder{{}, {HostDir: "/srv/store/projects/proj/uploads/u1"}} {
		spec := testSpec("proj", "svc")
		spec.Folder = folder
		if _, err := d.Deploy(context.Background(), spec, nil); err == nil {
			t.Fatalf("Deploy(%+v) succeeded without a fetch plan", folder)
		}
	}
}

func TestDeployRejectsDisallowedNamespace(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)
	spec := testSpec("proj", "svc")
	spec.Driver.K8s.Namespace = "other-ns"
	if _, err := d.Deploy(context.Background(), spec, nil); err == nil {
		t.Fatal("expected error for disallowed namespace")
	}
}

// ValidateSpec is the k8s runtime's only gate: placement.runtime,
// driver.k8s.image, and a namespace in runtime.namespaces.
func TestValidateSpecIsTheK8sGate(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)
	if err := d.ValidateSpec(testSpec("proj", "svc")); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
	for name, tc := range map[string]struct {
		edit func(*folderserver.Spec)
		want string
	}{
		"other placement": {func(s *folderserver.Spec) { s.Driver.Placement.Runtime = "docker" }, "placement.runtime"},
		"no block":        {func(s *folderserver.Spec) { s.Driver.K8s = nil }, "driver.k8s.image is required"},
		"no image":        {func(s *folderserver.Spec) { s.Driver.K8s.Image = "" }, "driver.k8s.image is required"},
		"no namespace":    {func(s *folderserver.Spec) { s.Driver.K8s.Namespace = "" }, "driver.k8s.namespace is required"},
		"other namespace": {func(s *folderserver.Spec) { s.Driver.K8s.Namespace = "other" }, "not in runtime.namespaces"},
	} {
		spec := testSpec("proj", "svc")
		tc.edit(&spec)
		if err := d.ValidateSpec(spec); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want containing %q", name, err, tc.want)
		}
	}
}

func TestStopDeletesDeploymentServiceAndSecret(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc"), nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}

	if err := d.Stop(context.Background(), []folderserver.Server{testServer}); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	name := "proj--svc"
	if _, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), name, metav1.GetOptions{}); err == nil {
		t.Fatal("expected deployment to be deleted")
	}
	if _, err := client.CoreV1().Services("svc-ns").Get(context.Background(), name, metav1.GetOptions{}); err == nil {
		t.Fatal("expected service to be deleted")
	}
	if _, err := client.CoreV1().Secrets("svc-ns").Get(context.Background(), d.accessSecretName("proj", "svc"), metav1.GetOptions{}); err == nil {
		t.Fatal("expected secret to be deleted")
	}
}

func TestStopUnknownServiceIsNotError(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Second)
	if err := d.Stop(context.Background(), []folderserver.Server{{ProjectID: "proj", Name: "missing", YAML: testYAML}}); err != nil {
		t.Fatalf("Stop on unknown service: %v", err)
	}
}

func TestObserveReportsRunningOnceReady(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, 30*time.Millisecond)

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc"), nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.Observe(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done })

	r := awaitReport(t, reports)
	if r.status != folderserver.StatusStarting {
		t.Fatalf("status = %q, want starting", r.status)
	}

	name := "proj--svc"
	dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dep.Status.ReadyReplicas = 1
	if _, err := client.AppsV1().Deployments("svc-ns").UpdateStatus(context.Background(), dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	r = awaitReport(t, reports)
	if r.status != folderserver.StatusRunning {
		t.Fatalf("status = %q, want running", r.status)
	}
	if r.projectID != "proj" || r.name != "svc" {
		t.Fatalf("unexpected report target: %+v", r)
	}
}

func TestObservedDeploymentStatus(t *testing.T) {
	one := int32(1)
	zero := int32(0)
	cases := []struct {
		name string
		dep  *appsv1.Deployment
		want string
	}{
		{"stopped", &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &zero}}, folderserver.StatusStopped},
		{"starting", &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &one}}, folderserver.StatusStarting},
		{"running", &appsv1.Deployment{
			Spec:   appsv1.DeploymentSpec{Replicas: &one},
			Status: appsv1.DeploymentStatus{ReadyReplicas: 1},
		}, folderserver.StatusRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := observedDeploymentStatus(tc.dep); got != tc.want {
				t.Fatalf("observedDeploymentStatus = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestObserveRetriesMissingDBService(t *testing.T) {
	one := int32(1)
	client := fake.NewSimpleClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "orphan-deployment", Namespace: "svc-ns", Labels: map[string]string{
			"app.kubernetes.io/managed-by": "piper", "piper.io/workload-kind": "serving",
		}, Annotations: map[string]string{"piper.io/project-id": "lost", "piper.io/workload-id": "orphan"}},
		Spec: appsv1.DeploymentSpec{Replicas: &one, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "orphan"}}},
	})
	calls, rowExists := 0, false
	cfg := testConfig(client)
	cfg.ReportStatus = func(folderserver.Server, string, string) error {
		calls++
		if !rowExists {
			return folderserver.ErrNotFound
		}
		return nil
	}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	d.observeOnce(context.Background())
	rowExists = true
	d.observeOnce(context.Background())
	d.observeOnce(context.Background())
	if calls != 3 {
		t.Fatalf("status reports = %d, want one on every tick", calls)
	}
}

// setReady makes every Deployment ready, as the cluster would.
func setReady(t *testing.T, client kubernetes.Interface) {
	t.Helper()
	deployments := client.AppsV1().Deployments("svc-ns")
	list, err := deployments.List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range list.Items {
		list.Items[i].Status.ReadyReplicas = 1
		if _, err := deployments.UpdateStatus(context.Background(), &list.Items[i], metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

// A redeploy that is ready before the next tick looks to Observe just like the
// deployment it replaced. It must be reported anyway: its row says starting.
func TestObserveReportsARedeployedService(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Hour)
	for i := range 2 {
		_, err := d.Deploy(ctx, testSpec("proj", "svc"), nil)
		if err != nil {
			t.Fatal(err)
		}
		setReady(t, client)
		d.observeOnce(ctx)
		if len(reports) != 1 {
			t.Fatalf("deployment %d: %d reports, want running", i+1, len(reports))
		}
		if r := <-reports; r.status != folderserver.StatusRunning {
			t.Fatalf("deployment %d: status = %q, want running", i+1, r.status)
		}
		if err := d.Stop(ctx, []folderserver.Server{testServer}); err != nil {
			t.Fatal(err)
		}
		if r := <-reports; r.status != folderserver.StatusStopped {
			t.Fatalf("Stop reported %q, want stopped", r.status)
		}
	}
}

// A tick that has already listed the Deployment reports it before Stop reports
// it stopped, never after.
func TestObserveDoesNotReviveAStoppedService(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Hour)
	_, err := d.Deploy(ctx, testSpec("proj", "svc"), nil)
	if err != nil {
		t.Fatal(err)
	}
	setReady(t, client)

	report := d.cfg.ReportStatus
	stopDone := make(chan error, 1)
	var once sync.Once
	d.cfg.ReportStatus = func(s folderserver.Server, status, reason string) error {
		// The tick has its list; a stop arrives now.
		once.Do(func() {
			go func() { stopDone <- d.Stop(ctx, []folderserver.Server{testServer}) }()
			time.Sleep(50 * time.Millisecond)
		})
		return report(s, status, reason)
	}
	d.observeOnce(ctx)
	if err := <-stopDone; err != nil {
		t.Fatal(err)
	}
	d.observeOnce(ctx)
	if first, last := <-reports, <-reports; first.status != folderserver.StatusRunning || last.status != folderserver.StatusStopped || len(reports) != 0 {
		t.Fatalf("reports = %q, %q and %d more; want running, then stopped as the last", first.status, last.status, len(reports))
	}
}

// Adversarial QA 2026-11-18 F12: a crashing serving pod is reported failed
// with the container's exit and termination message, not a bare "failed".
// Which pod states count is TestPodFailureReason's (internal/manifest/k8s).
func TestObserveReportsWhyAServiceFailed(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, 30*time.Millisecond)
	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc"), nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), "proj--svc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "svc-pod", Namespace: "svc-ns", Labels: dep.Spec.Selector.MatchLabels},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "serving",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off 10s"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				ExitCode: 128, Reason: "StartError", Message: `exec: "serve": executable file not found in $PATH`,
			}},
		}}},
	}
	if _, err := client.CoreV1().Pods("svc-ns").Create(context.Background(), pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.Observe(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	r := awaitReport(t, reports)
	want := `container serving exited with code 128 (StartError): exec: "serve": executable file not found in $PATH`
	if r.status != folderserver.StatusFailed || r.reason != want {
		t.Fatalf("report = %+v, want failed with %q", r, want)
	}
}

// The health check runs once after a start, as on the other runtimes: a
// readiness probe would take a busy server out of service.
func TestDeployHandsTheHealthCheckToAStartupProbe(t *testing.T) {
	for path, want := range map[string]string{"": "port", "/": "port", "/v2/ready": "/v2/ready"} {
		client := fake.NewSimpleClientset()
		d, _ := newTestDriver(t, client, time.Hour)
		spec := testSpec("proj", "svc")
		spec.HealthPath = path
		if _, err := d.Deploy(context.Background(), spec, nil); err != nil {
			t.Fatal(err)
		}
		dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), "proj--svc", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		c := dep.Spec.Template.Spec.Containers[0]
		if c.StartupProbe == nil || c.ReadinessProbe != nil || c.LivenessProbe != nil {
			t.Fatalf("health_path %q: probes startup=%v readiness=%v liveness=%v", path, c.StartupProbe, c.ReadinessProbe, c.LivenessProbe)
		}
		got := "port"
		if c.StartupProbe.HTTPGet != nil {
			got = c.StartupProbe.HTTPGet.Path
		}
		if got != want {
			t.Fatalf("health_path %q checks %q, want %q", path, got, want)
		}
	}
}

// Two instances in one namespace, for a model service and a TensorBoard of the same
// name, see and touch only their own objects.
func TestTwoInstancesSideBySide(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleClientset()
	type instance struct {
		*Driver
		name, secret string
		reports      []string
	}
	open := func(kind, name, secret string, objectName func(string, string) string, prefix string) *instance {
		in := &instance{name: name, secret: secret}
		cfg := testConfig(client)
		cfg.Kind, cfg.ObjectName, cfg.SecretPrefix, cfg.ArtifactFetcherImage = kind, objectName, prefix, "piper:test"
		cfg.ReportStatus = func(s folderserver.Server, status, _ string) error {
			in.reports = append(in.reports, s.ProjectID+"/"+s.Name+" "+status)
			return nil
		}
		d, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		in.Driver = d
		if _, err := d.Deploy(ctx, testSpec("proj", "svc"), nil); err != nil {
			t.Fatal(err)
		}
		return in
	}
	a := open("serving", "proj--svc", "piper-svc-351e9e1e3a9811df-access", testConfig(client).ObjectName, "piper-svc-")
	b := open("tensorboard", "piper-tb-proj-svc", "piper-tb-351e9e1e3a9811df-access",
		func(projectID, name string) string { return "piper-tb-" + projectID + "-" + name }, "piper-tb-")
	exists := func(in *instance) bool {
		t.Helper()
		deployment, err := client.AppsV1().Deployments("svc-ns").Get(ctx, in.name, metav1.GetOptions{})
		_, serviceErr := client.CoreV1().Services("svc-ns").Get(ctx, in.name, metav1.GetOptions{})
		_, secretErr := client.CoreV1().Secrets("svc-ns").Get(ctx, in.secret, metav1.GetOptions{})
		if (err == nil) != (serviceErr == nil) || (err == nil) != (secretErr == nil) {
			t.Fatalf("%s: %v, %v, %v", in.name, err, serviceErr, secretErr)
		}
		if err == nil && deployment.Spec.Template.Spec.Containers[0].Name != in.cfg.Kind {
			t.Fatalf("%s: container = %+v", in.name, deployment.Spec.Template.Spec.Containers[0])
		}
		return err == nil
	}
	if !exists(a) || !exists(b) {
		t.Fatal("not both are deployed")
	}
	for _, in := range []*instance{a, b} {
		in.observeOnce(ctx)
	}
	if err := a.Stop(ctx, []folderserver.Server{testServer}); err != nil {
		t.Fatal(err)
	}
	if exists(a) || !exists(b) {
		t.Fatal("Stop did not remove its own server alone")
	}
	for _, in := range []*instance{a, b} {
		in.observeOnce(ctx)
	}
	if want := []string{"proj/svc starting", "proj/svc stopped"}; !slices.Equal(a.reports, want) {
		t.Fatalf("reports = %q, want %q", a.reports, want)
	}
	if want := []string{"proj/svc starting", "proj/svc starting"}; !slices.Equal(b.reports, want) {
		t.Fatalf("reports of the other = %q, want %q", b.reports, want)
	}
}

// What a deployment replaces ends first, and each report says which one it is about.
func TestDeployReplaces(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Hour)
	deploy := func(id string, replaces ...folderserver.Server) {
		t.Helper()
		spec := testSpec("proj", "svc")
		spec.Deployment = id
		if _, err := d.Deploy(ctx, spec, replaces); err != nil {
			t.Fatal(err)
		}
	}
	want := func(deployment, status, reason string) {
		t.Helper()
		if r := <-reports; r != (statusReport{"proj", "svc", deployment, status, reason}) {
			t.Fatalf("report = %+v, want %s %s %q", r, deployment, status, reason)
		}
	}
	deploy("") // from before deployments had ids
	setReady(t, client)
	d.observeOnce(ctx)
	want("", folderserver.StatusRunning, "")
	deploy("two", testServer)
	want("", folderserver.StatusStopped, history.ReasonReplaced)
	d.observeOnce(ctx)
	want("two", folderserver.StatusStarting, "")
	deployment, err := client.AppsV1().Deployments("svc-ns").Get(ctx, "proj--svc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := deployment.Spec.Selector.MatchLabels[k8smanifest.LabelDeployment]; ok {
		t.Fatal("the id is in the selector, which cannot change")
	}

	// A version that cannot be made leaves the one that runs alone.
	two := testServer
	two.Deployment = "two"
	spec := testSpec("proj", "svc")
	spec.Driver.K8s.Resources.Memory = "much"
	if _, err := d.Deploy(ctx, spec, []folderserver.Server{two}); err == nil {
		t.Fatal("deployed")
	}
	if len(reports) != 0 {
		t.Fatalf("reports = %+v", <-reports)
	}
	if _, err := client.AppsV1().Deployments("svc-ns").Get(ctx, "proj--svc", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
}
