package localdriver

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// The life of a service is tested in internal/hostserver, once. Here is what the
// driver gives it to run, and what it makes of a report.

// fakeBackend starts services on the fake engine.
type fakeBackend struct {
	engine      *enginetest.Fake
	requests    chan servingdriver.RunRequest
	modelDir    string // where the backend serves the model folder; empty: the host folder
	validateErr error
	runErr      error
}

func (b *fakeBackend) ValidateSpec(manifest.DriverSpec) error { return b.validateErr }

func (b *fakeBackend) ModelDir(hostDir string) string {
	if b.modelDir != "" {
		return b.modelDir
	}
	return hostDir
}

func (b *fakeBackend) Run(_ context.Context, s hostserver.Server, req servingdriver.RunRequest, onExit func(hostserver.Exit)) error {
	b.requests <- req
	if b.runErr != nil {
		return b.runErr
	}
	b.engine.Run(s, onExit)
	b.engine.Answer(s)
	return nil
}

type statusReport struct{ projectID, name, status, reason string }

func newTestDriver(t *testing.T) (*Driver, *fakeBackend, chan statusReport) {
	t.Helper()
	backend := &fakeBackend{engine: enginetest.NewFake(t), requests: make(chan servingdriver.RunRequest, 4)}
	reports := make(chan statusReport, 16)
	return New(Config{Engine: backend.engine, Driver: backend, ReportStatus: func(projectID, name, status, reason string) error {
		reports <- statusReport{projectID, name, status, reason}
		return nil
	}}), backend, reports
}

func testSpec(projectID, name string, port int) serving.ModelService {
	return serving.ModelService{
		Metadata: manifest.ObjectMeta{ProjectID: projectID, Name: name},
		Spec: serving.ModelServiceSpec{
			Run: serving.ModelServiceRun{Command: []string{"serve"}, Port: port},
		},
	}
}

func artifactResolved() serving.ResolvedModel {
	return serving.ResolvedModel{ModelPlan: serving.ModelPlan{HostDir: "/models/proj"}}
}

func awaitReport(t *testing.T, reports chan statusReport, want statusReport) {
	t.Helper()
	select {
	case r := <-reports:
		if r != want {
			t.Fatalf("report = %+v, want %+v", r, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("no report, want %+v", want)
	}
}

func TestDeployRejectsEmptyCommand(t *testing.T) {
	d, _, _ := newTestDriver(t)
	spec := testSpec("proj", "svc", 8080)
	spec.Spec.Run.Command = nil
	if _, err := d.Deploy(t.Context(), spec, artifactResolved(), ""); err == nil {
		t.Fatal("expected error for empty command")
	}
}

// Without run.port the program, the health check and the endpoint get one chosen port.
func TestDeployWithoutAPort(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	endpoints := map[string]bool{}
	for _, name := range []string{"a", "b"} {
		svc, err := d.Deploy(t.Context(), testSpec("proj", name, 0), artifactResolved(), "")
		if err != nil {
			t.Fatal(err)
		}
		awaitReport(t, reports, statusReport{"proj", name, serving.StatusRunning, ""})
		if want := "http://127.0.0.1:" + (<-backend.requests).Env["PIPER_SERVICE_PORT"]; svc.Endpoint != want {
			t.Fatalf("endpoint = %s, the program was told %s", svc.Endpoint, want)
		}
		endpoints[svc.Endpoint] = true
	}
	if len(endpoints) != 2 {
		t.Fatalf("two services share a port: %v", endpoints)
	}
}

// The local driver's gate is its backend's: docker and baremetal differ
// only there.
func TestValidateSpecIsTheBackends(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.validateErr = errors.New("driver.docker.image is required")
	if err := d.ValidateSpec(testSpec("proj", "svc", 8080)); !errors.Is(err, backend.validateErr) {
		t.Fatalf("ValidateSpec() = %v, want the backend's error", err)
	}
}

func TestDeployStopAndRecover(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	port := enginetest.FreePort(t)
	spec := testSpec("proj", "svc", port)
	spec.Spec.Run.HealthPath = "/healthz"
	svc, err := d.Deploy(t.Context(), spec, artifactResolved(), "yaml-body")
	if err != nil {
		t.Fatal(err)
	}
	server := hostserver.Server{ProjectID: "proj", Name: "svc", Port: port, ReadyPath: "/healthz"}
	if svc.Status != serving.StatusStarting || svc.Endpoint != server.Endpoint() || svc.YAML != "yaml-body" || svc.ProjectID != "proj" || svc.Name != "svc" {
		t.Fatalf("service = %+v", svc)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", serving.StatusRunning, ""})
	if got := backend.engine.Started(); !slices.Equal(got, []hostserver.Server{server}) {
		t.Fatalf("started %+v, want %+v", got, server)
	}
	if _, err := d.Deploy(t.Context(), testSpec("proj", "svc", port), artifactResolved(), ""); err == nil {
		t.Fatal("deployed twice")
	}
	if err := d.Stop(t.Context(), svc); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", serving.StatusStopped, ""})

	d, backend, reports = newTestDriver(t)
	backend.engine.Ended = map[string]hostserver.Exit{"over": {}}
	if err := d.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "over", serving.StatusStopped, ""})
}

func TestReadyPathDefaultsToTheRoot(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	if _, err := d.Deploy(t.Context(), testSpec("proj", "svc", enginetest.FreePort(t)), artifactResolved(), ""); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", serving.StatusRunning, ""})
	if got := backend.engine.Started()[0].ReadyPath; got != "/" {
		t.Fatalf("ReadyPath = %q", got)
	}
}

// PIPER_MODEL_DIR is where the backend serves the folder; the backend still
// gets the host folder to mount. The manifest's env is added, resolved values last.
func TestDeployEnv(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.runErr = errors.New("only the request matters here")
	system := map[string]string{"PIPER_MODEL_DIR": "/models/proj", "PIPER_SERVICE_NAME": "svc", "PIPER_SERVICE_PORT": "8080"}
	model, spec := artifactResolved(), testSpec("proj", "svc", 8080)
	deploy := func() servingdriver.RunRequest {
		t.Helper()
		if _, err := d.Deploy(t.Context(), spec, model, ""); err != nil {
			t.Fatal(err)
		}
		req := <-backend.requests
		if err := d.Stop(t.Context(), &serving.Service{ProjectID: "proj", Name: "svc"}); err != nil {
			t.Fatal(err)
		}
		if req.ModelDir != model.HostDir || !slices.Equal(req.Command, []string{"serve"}) {
			t.Fatalf("request = %+v", req)
		}
		return req
	}
	if got := deploy().Env; !maps.Equal(got, system) {
		t.Fatalf("env = %v, want %v", got, system)
	}

	backend.modelDir, system["PIPER_MODEL_DIR"] = servingdriver.ContainerModelDir, servingdriver.ContainerModelDir
	spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PLAIN", Value: "x"}, {Name: "PASSWORD", Value: "unresolved"}}
	d.cfg.EnvResolver = resolveSecret
	system["PLAIN"], system["PASSWORD"] = "x", "hunter2-secret"
	if got := deploy().Env; !maps.Equal(got, system) {
		t.Fatalf("env = %v, want %v", got, system)
	}
}

const secretYAML = "spec: {options: {env: [{name: PASSWORD, value: x}]}}"

func resolveSecret(context.Context, string, []manifest.EnvVar) ([]string, error) {
	return []string{"PASSWORD=hunter2-secret"}, nil
}

// The runtime hands out what the service printed; the driver hides the values of
// its env, and shows nothing when it cannot tell them.
func TestServiceLogHidesEnv(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.engine.Printed = []string{"logging in with hunter2-secret", "ready"}
	d.cfg.EnvResolver = resolveSecret
	svc := &serving.Service{ProjectID: "proj", Name: "svc", YAML: secretYAML}
	var got []string
	emit := func(l workloadlog.Line) error { got = append(got, l.Text); return nil }
	if err := d.Logs(t.Context(), svc, "", false, emit); err != nil {
		t.Fatal(err)
	}
	if want := []string{"logging in with [REDACTED]", "ready"}; !slices.Equal(got, want) {
		t.Fatalf("log = %q, want %q", got, want)
	}

	got = nil
	d.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) {
		return nil, errors.New("credential is gone")
	}
	if err := d.Logs(t.Context(), svc, "", false, emit); err == nil || len(got) != 0 {
		t.Fatalf("log = %q, err = %v; want no line and the error", got, err)
	}
}

// A failure's reason has the last line the service printed, without the values of
// its env.
func TestFailureReasonHidesEnv(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	d.cfg.EnvResolver = resolveSecret
	spec := testSpec("proj", "svc", enginetest.FreePort(t))
	spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PASSWORD", Value: "x"}}
	if _, err := d.Deploy(t.Context(), spec, artifactResolved(), ""); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", serving.StatusRunning, ""})
	backend.engine.Exit("proj", "svc", hostserver.Exit{Failed: true, LastLine: "cannot log in with hunter2-secret"})
	awaitReport(t, reports, statusReport{"proj", "svc", serving.StatusFailed, "exited; last output: cannot log in with [REDACTED]"})
}
