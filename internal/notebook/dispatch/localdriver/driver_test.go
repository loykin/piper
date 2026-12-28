package localdriver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// The life of a notebook server is tested in internal/hostserver, once. Here is what
// the driver gives it to run, with which port, and what it makes of a report.

// fakeBackend starts notebook servers on the fake engine.
type fakeBackend struct {
	engine      *enginetest.Fake
	requests    chan notebookdriver.RunRequest
	validateErr error
}

func (b *fakeBackend) ValidateSpec(notebook.Notebook) error { return b.validateErr }

func (b *fakeBackend) Env(_ notebook.Notebook, workDir string) string { return workDir + "/.venv" }

func (b *fakeBackend) Run(_ context.Context, s hostserver.Server, req notebookdriver.RunRequest, onExit func(hostserver.Exit)) error {
	b.requests <- req
	b.engine.Run(s, onExit)
	b.engine.Answer(s)
	return nil
}

type statusReport struct {
	projectID, name string
	notebook.StatusReport
}

func newTestDriver(t *testing.T) (*Driver, *fakeBackend, chan statusReport) {
	t.Helper()
	backend := &fakeBackend{engine: enginetest.NewFake(t), requests: make(chan notebookdriver.RunRequest, 4)}
	reports := make(chan statusReport, 16)
	return New(Config{
		Engine: backend.engine, Driver: backend, NotebooksRoot: t.TempDir(), PortRange: "18888-18899",
		ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
			reports <- statusReport{projectID, name, r}
			return nil
		},
	}), backend, reports
}

func testSpec(projectID, name string) notebook.Notebook {
	return notebook.Notebook{
		Metadata: manifest.ObjectMeta{ProjectID: projectID, Name: name},
	}
}

func awaitReport(t *testing.T, reports chan statusReport, name, status string) statusReport {
	t.Helper()
	select {
	case r := <-reports:
		if r.projectID != "proj" || r.name != name || r.Status != status {
			t.Fatalf("report = %+v, want %s %s", r, name, status)
		}
		return r
	case <-time.After(10 * time.Second):
		t.Fatalf("no report, want %s %s", name, status)
		return statusReport{}
	}
}

func TestProvisionVolumeCreatesWorkDir(t *testing.T) {
	d, _, _ := newTestDriver(t)
	vol := &notebook.NotebookVolume{ID: "vol-1"}
	if err := d.ProvisionVolume(context.Background(), vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if _, err := os.Stat(vol.WorkDir); err != nil {
		t.Fatalf("work dir not created: %v", err)
	}
}

func TestProvisionVolumeRequiresID(t *testing.T) {
	d, _, _ := newTestDriver(t)
	if err := d.ProvisionVolume(context.Background(), &notebook.NotebookVolume{}, testSpec("proj", "nb")); err == nil {
		t.Fatal("expected error for empty volume id")
	}
}

func TestDeprovisionVolumeRemovesWorkDir(t *testing.T) {
	d, _, _ := newTestDriver(t)
	vol := &notebook.NotebookVolume{ID: "vol-1"}
	if err := d.ProvisionVolume(context.Background(), vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if err := d.DeprovisionVolume(context.Background(), vol); err != nil {
		t.Fatalf("DeprovisionVolume: %v", err)
	}
	if _, err := os.Stat(vol.WorkDir); !os.IsNotExist(err) {
		t.Fatalf("work dir still exists after deprovision: %v", err)
	}
}

func TestDeprovisionVolumeRejectsPathTraversal(t *testing.T) {
	d, _, _ := newTestDriver(t)
	// DeprovisionVolume recomputes the target dir from vol.ID (not
	// vol.WorkDir), so the traversal payload belongs in ID.
	vol := &notebook.NotebookVolume{ID: "../outside"}
	if err := d.DeprovisionVolume(context.Background(), vol); err == nil {
		t.Fatal("expected path-traversal rejection")
	}
}

// The local driver's gate is its backend's: docker and baremetal differ
// only there. A new volume is a host directory and needs nothing.
func TestValidateSpecIsTheBackends(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.validateErr = errors.New("driver.docker.image is required")
	if err := d.ValidateSpec(testSpec("proj", "nb")); !errors.Is(err, backend.validateErr) {
		t.Fatalf("ValidateSpec() = %v, want the backend's error", err)
	}
	if err := d.ValidateNewVolume(testSpec("proj", "nb")); err != nil {
		t.Fatalf("ValidateNewVolume() = %v, want nil", err)
	}
}

// Start returns at once what the server will have, and it does.
func TestStartStopAndRecover(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}
	spec := testSpec("proj", "nb")
	spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PLAIN", Value: "x"}}
	nb, err := d.Start(t.Context(), spec, vol, "")
	if err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, "nb", notebook.StatusRunning)
	server := backend.engine.Started()[0]
	if nb.Token == "" || nb.Endpoint != server.Endpoint() || nb.WorkDir != vol.WorkDir || nb.Env != vol.WorkDir+"/.venv" {
		t.Fatalf("notebook = %+v, server = %+v", nb, server)
	}
	if server.ReadyPath != "/projects/proj/notebooks/nb/proxy/api" {
		t.Fatalf("server = %+v", server)
	}
	if req := <-backend.requests; req.Token != nb.Token || req.WorkDir != nb.WorkDir || req.BaseURL != "/projects/proj/notebooks/nb/proxy/" ||
		!slices.Equal(req.ExtraEnv, []string{"PLAIN=x"}) {
		t.Fatalf("request = %+v", req)
	}
	if _, err := d.Start(t.Context(), spec, vol, ""); err == nil {
		t.Fatal("started twice")
	}
	if err := d.Stop(t.Context(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, "nb", notebook.StatusStopped)

	d, backend, reports = newTestDriver(t)
	backend.engine.Ended = map[string]hostserver.Exit{"over": {}}
	if err := d.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, "over", notebook.StatusStopped)
}

// A value that cannot be resolved fails the start, which has returned by then.
func TestEnvThatCannotBeResolvedFailsTheStart(t *testing.T) {
	d, _, reports := newTestDriver(t)
	gone := errors.New("credential is gone")
	d.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) { return nil, gone }
	spec := testSpec("proj", "nb")
	spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PASSWORD", Value: "x"}}
	if _, err := d.Start(t.Context(), spec, &notebook.NotebookVolume{WorkDir: t.TempDir()}, ""); err != nil {
		t.Fatal(err)
	}
	if r := awaitReport(t, reports, "nb", notebook.StatusFailed); r.Reason != gone.Error() {
		t.Fatalf("reason = %q", r.Reason)
	}
}

// A failure is told by the last line of the log, without the token.
func TestFailureReasonHidesTheToken(t *testing.T) {
	d, backend, reports := newTestDriver(t)
	nb, err := d.Start(t.Context(), testSpec("proj", "nb"), &notebook.NotebookVolume{WorkDir: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports, "nb", notebook.StatusRunning)
	backend.engine.Exit("proj", "nb", hostserver.Exit{Failed: true, LastLine: "ERROR: no jupyterlab for " + nb.Token})
	r := awaitReport(t, reports, "nb", notebook.StatusFailed)
	if !strings.Contains(r.Reason, "ERROR: no jupyterlab") || strings.Contains(r.Reason, nb.Token) {
		t.Fatalf("report = %+v", r)
	}
}

// The log hides the notebook's credentials and its token, not its plain env.
func TestLogHidesCredentialsOnly(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.engine.Printed = []string{"info: hunter2-secret at tok-1234"}
	d.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) {
		return []string{"PASSWORD=hunter2-secret"}, nil
	}
	nb := &notebook.NotebookServer{ProjectID: "proj", Name: "nb", Token: "tok-1234",
		YAML: "spec: {options: {env: [{name: LEVEL, value: info}, {name: PASSWORD, valueFrom: {credentialRef: {name: c, key: k}}}]}}"}
	var got []string
	if err := d.Logs(t.Context(), nb, "", false, func(l workloadlog.Line) error { got = append(got, l.Text); return nil }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"info: [REDACTED] at [REDACTED]"}; !slices.Equal(got, want) {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

// A notebook gets a port of notebook.port_range; which one is hostserver's.
func TestPortIsOfTheRange(t *testing.T) {
	backend, port := &fakeBackend{engine: enginetest.NewFake(t), requests: make(chan notebookdriver.RunRequest, 4)}, enginetest.FreePort(t)
	d := New(Config{
		Engine: backend.engine, Driver: backend, NotebooksRoot: t.TempDir(), PortRange: fmt.Sprintf("%d-%d", port, port),
		ReportStatus: func(string, string, notebook.StatusReport) error { return nil },
	})
	nb, err := d.Start(t.Context(), testSpec("proj", "nb"), &notebook.NotebookVolume{WorkDir: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("http://127.0.0.1:%d", port); nb.Endpoint != want {
		t.Fatalf("endpoint = %s, want %s", nb.Endpoint, want)
	}
	if _, err := d.Start(t.Context(), testSpec("proj", "nb2"), &notebook.NotebookVolume{WorkDir: t.TempDir()}, ""); err == nil {
		t.Fatal("two notebooks got the one port of the range")
	}
	// The start goes on in the background, in the test's folders; a stop waits for it.
	if err := d.Stop(t.Context(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatal(err)
	}
}

// The server prints its start arguments, so its token must not reach the log, nor
// may the values of its env. The engines hand out what it printed.
func TestNotebookLogHidesTokenAndEnv(t *testing.T) {
	d, backend, _ := newTestDriver(t)
	backend.engine.Printed = []string{"started with tok-1234567890", "logging in with hunter2-secret", "ready"}
	d.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) {
		return []string{"PASSWORD=hunter2-secret"}, nil
	}
	nb := &notebook.NotebookServer{ProjectID: "proj", Name: "nb", Token: "tok-1234567890", YAML: "spec: {options: {env: [{name: PASSWORD, value: x}]}}"}
	var got []string
	if err := d.Logs(t.Context(), nb, "", false, func(l workloadlog.Line) error {
		got = append(got, l.Text)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"started with [REDACTED]", "logging in with [REDACTED]", "ready"}; !slices.Equal(got, want) {
		t.Fatalf("log = %q, want %q", got, want)
	}
}
