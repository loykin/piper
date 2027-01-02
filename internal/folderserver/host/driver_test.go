package host

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/workloadlog"
)

// The life of a server is tested in internal/hostserver, once. Here is what the
// driver gives it to run, and what it makes of a report.

// fakeBackend starts servers on the fake engine.
type fakeBackend struct {
	engine      *enginetest.Fake
	requests    chan RunRequest
	mounts      bool // the program reads the folder at the mount path, as in a container
	validateErr error
	runErr      error
}

func (b *fakeBackend) ValidateSpec(manifest.ServiceDriverSpec) error { return b.validateErr }

func (b *fakeBackend) FolderPath(hostDir, mountPath string) string {
	if b.mounts {
		return mountPath
	}
	return hostDir
}

func (b *fakeBackend) Run(_ context.Context, s hostserver.Server, req RunRequest, onExit func(hostserver.Exit)) error {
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
	backend := &fakeBackend{engine: enginetest.NewFake(t), requests: make(chan RunRequest, 4)}
	reports := make(chan statusReport, 16)
	return New(Config{Engine: backend.engine, Backend: backend, PortRange: "20000-29999", ReportStatus: func(s folderserver.Server, status, reason string) error {
		reports <- statusReport{s.ProjectID, s.Name, status, reason}
		return nil
	}}), backend, reports
}

func testSpec(projectID, name string, port int) folderserver.Spec {
	return folderserver.Spec{
		ProjectID: projectID, Name: name,
		Folder: folderserver.Folder{HostDir: "/models/proj"}, FolderEnv: "PIPER_MODEL_DIR", MountPath: "/piper/model",
		Command: []string{"serve"}, Port: port,
	}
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
	spec.Command = nil
	if _, err := d.Deploy(t.Context(), spec, nil); err == nil {
		t.Fatal("expected error for empty command")
	}
}

// Without a port the program, the health check and the endpoint get one chosen port.
func TestDeployWithoutAPort(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	endpoints := map[string]bool{}
	for _, name := range []string{"a", "b"} {
		svc, err := d.Deploy(t.Context(), testSpec("proj", name, 0), nil)
		if err != nil {
			t.Fatal(err)
		}
		awaitReport(t, reports, statusReport{"proj", name, folderserver.StatusRunning, ""})
		if want := "http://127.0.0.1:" + (<-backend.requests).Env["PIPER_SERVICE_PORT"]; svc.Endpoint != want {
			t.Fatalf("endpoint = %s, the program was told %s", svc.Endpoint, want)
		}
		endpoints[svc.Endpoint] = true
	}
	if len(endpoints) != 2 {
		t.Fatalf("two servers share a port: %v", endpoints)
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
	spec.HealthPath = "/healthz"
	placed, err := d.Deploy(t.Context(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := hostserver.Server{ProjectID: "proj", Name: "svc", Port: port, ReadyPath: "/healthz"}
	if placed != (folderserver.Placement{Endpoint: server.Endpoint()}) {
		t.Fatalf("placement = %+v", placed)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", folderserver.StatusRunning, ""})
	if got := backend.engine.Started(); !slices.Equal(got, []hostserver.Server{server}) {
		t.Fatalf("started %+v, want %+v", got, server)
	}
	if _, err := d.Deploy(t.Context(), testSpec("proj", "svc", port), nil); err == nil {
		t.Fatal("deployed twice")
	}
	if err := d.Stop(t.Context(), []folderserver.Server{{ProjectID: "proj", Name: "svc"}}); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", folderserver.StatusStopped, ""})

	d, backend, reports = newTestDriver(t)
	backend.engine.Ended = map[string]hostserver.Exit{"over": {}}
	if err := d.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "over", folderserver.StatusStopped, ""})
}

func TestReadyPathDefaultsToTheRoot(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	if _, err := d.Deploy(t.Context(), testSpec("proj", "svc", enginetest.FreePort(t)), nil); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", folderserver.StatusRunning, ""})
	if got := backend.engine.Started()[0].ReadyPath; got != "/" {
		t.Fatalf("ReadyPath = %q", got)
	}
}

// The folder's variable is where the backend has the folder; the backend still
// gets the host folder to mount. The manifest's env is added, resolved values last.
func TestDeployEnv(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.runErr = errors.New("only the request matters here")
	system := map[string]string{"PIPER_MODEL_DIR": "/models/proj", "PIPER_SERVICE_NAME": "svc", "PIPER_SERVICE_PORT": "8080"}
	spec := testSpec("proj", "svc", 8080)
	deploy := func() RunRequest {
		t.Helper()
		if _, err := d.Deploy(t.Context(), spec, nil); err != nil {
			t.Fatal(err)
		}
		req := <-backend.requests
		if err := d.Stop(t.Context(), []folderserver.Server{{ProjectID: "proj", Name: "svc"}}); err != nil {
			t.Fatal(err)
		}
		if req.HostDir != spec.Folder.HostDir || req.MountPath != spec.MountPath || !slices.Equal(req.Command, []string{"serve"}) {
			t.Fatalf("request = %+v", req)
		}
		return req
	}
	if got := deploy().Env; !maps.Equal(got, system) {
		t.Fatalf("env = %v, want %v", got, system)
	}

	backend.mounts, system["PIPER_MODEL_DIR"] = true, spec.MountPath
	spec.Options.Env = []manifest.EnvVar{{Name: "PLAIN", Value: "x"}, {Name: "PASSWORD", Value: "unresolved"}}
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

// The runtime hands out what the server printed; the driver hides the values of
// its env, and shows nothing when it cannot tell them.
func TestServiceLogHidesEnv(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.engine.Printed = []string{"logging in with hunter2-secret", "ready"}
	d.cfg.EnvResolver = resolveSecret
	svc := folderserver.Server{ProjectID: "proj", Name: "svc", YAML: secretYAML}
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

// A failure's reason has the last line the server printed, without the values of
// its env.
func TestFailureReasonHidesEnv(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	d.cfg.EnvResolver = resolveSecret
	spec := testSpec("proj", "svc", enginetest.FreePort(t))
	spec.Options.Env = []manifest.EnvVar{{Name: "PASSWORD", Value: "x"}}
	if _, err := d.Deploy(t.Context(), spec, nil); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, statusReport{"proj", "svc", folderserver.StatusRunning, ""})
	backend.engine.Exit("proj", "svc", hostserver.Exit{Failed: true, LastLine: "cannot log in with hunter2-secret"})
	awaitReport(t, reports, statusReport{"proj", "svc", folderserver.StatusFailed, "exited; last output: cannot log in with [REDACTED]"})
}

// A name has one port and one set of files on a host: the old one ends first. When
// that fails, or the new one cannot be started at all, the old one runs on.
func TestDeployReplaces(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	var reports []string
	gone := false
	d.cfg.ReportStatus = func(s folderserver.Server, status, reason string) error {
		if gone {
			return folderserver.ErrNotFound
		}
		reports = append(reports, strings.TrimSpace(s.Deployment+" "+status+" "+reason))
		return nil
	}
	d = New(d.cfg)
	deploy := func(id string, replaces ...string) error {
		spec := testSpec("proj", "svc", enginetest.FreePort(t))
		spec.Deployment = id
		var old []folderserver.Server
		for _, r := range replaces {
			old = append(old, folderserver.Server{ProjectID: "proj", Name: "svc", Deployment: r})
		}
		_, err := d.Deploy(t.Context(), spec, old)
		if err == nil {
			<-backend.requests
		}
		return err
	}
	active := func(want string) {
		t.Helper()
		if got := d.runtime.Active(); len(got) != 1 || got[0].Deployment != want {
			t.Fatalf("active = %+v, want %s", got, want)
		}
	}
	if err := deploy("one"); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("the daemon does not answer")
	backend.engine.FailStops(broken)
	if err := deploy("two", "one"); !errors.Is(err, broken) {
		t.Fatalf("deploy = %v", err)
	}
	active("one")
	backend.engine.FailStops(nil)
	d.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) { return nil, broken }
	spec := testSpec("proj", "svc", enginetest.FreePort(t))
	spec.Options.Env = []manifest.EnvVar{{Name: "A"}}
	if _, err := d.Deploy(t.Context(), spec, []folderserver.Server{{ProjectID: "proj", Name: "svc", Deployment: "one"}}); !errors.Is(err, broken) {
		t.Fatalf("deploy = %v", err)
	}
	active("one")
	reports = nil
	if err := deploy("three", "two", "one"); err != nil {
		t.Fatal(err)
	}
	active("three")
	if want := []string{"two stopped replaced", "one stopped replaced"}; !slices.Equal(reports[:2], want) {
		t.Fatalf("reports = %q, want %q first", reports, want)
	}
	// It ended by itself a moment ago and its row is gone: nothing is in the way.
	gone = true
	if err := deploy("four", "three"); err != nil {
		t.Fatal(err)
	}
	active("four")
}
