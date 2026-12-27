package localdriver

import (
	"context"
	"errors"
	"fmt"
	"github.com/loykin/piper/internal/workloadlog"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	notebookdriver "github.com/loykin/piper/internal/notebook/notebookdriver"
)

// fakeRuntime is a fake notebookdriver.Driver, mirroring
// internal/notebook/worker/worker_test.go's conformanceRuntime pattern so the
// two-phase async start/report contract can be exercised without a real
// docker/process backend.
type fakeRuntime struct {
	mu          sync.Mutex
	started     []notebookdriver.StartRequest
	startErr    error
	printed     []string // the log of every server
	validateErr error
	prepare     func(context.Context) error // the start itself, e.g. an image pull
	onStop      func()
	block       chan struct{} // if set, Start waits on this before returning
	silent      bool          // the server does not answer yet, e.g. it installs
	servers     []*http.Server

	recoverFn func(ctx context.Context, onRecovered func(notebookdriver.RecoveredHandle) func(string), onTerminal func(notebookdriver.RecoveredHandle, string)) error
}

func (r *fakeRuntime) Start(ctx context.Context, req notebookdriver.StartRequest) (*notebookdriver.StartedHandle, error) {
	if r.prepare != nil {
		if err := r.prepare(ctx); err != nil {
			return nil, err
		}
	}
	if r.block != nil {
		<-r.block
	}
	r.mu.Lock()
	r.started = append(r.started, req)
	r.mu.Unlock()
	if r.startErr != nil {
		return nil, r.startErr
	}
	if !r.silent {
		r.serve(req.Port)
	}
	return &notebookdriver.StartedHandle{Endpoint: "http://127.0.0.1:0", PID: 4242}, nil
}

// serve answers on port as Jupyter does.
func (r *fakeRuntime) serve(port int) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		panic(err)
	}
	r.mu.Lock()
	srv := &http.Server{Handler: http.NotFoundHandler()}
	r.servers = append(r.servers, srv)
	r.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
}

func (r *fakeRuntime) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, srv := range r.servers {
		_ = srv.Close()
	}
	r.servers = nil
}

func (r *fakeRuntime) Logs(_ context.Context, _, _ string, _ bool, emit func(workloadlog.Line) error) error {
	for _, text := range r.printed {
		if err := emit(workloadlog.Line{Text: text}); err != nil {
			return err
		}
	}
	return nil
}

func (r *fakeRuntime) RemoveLog(string) error { return nil }

func (r *fakeRuntime) Stop(context.Context, string) error {
	if r.onStop != nil {
		r.onStop()
	}
	r.close()
	return nil
}

func (r *fakeRuntime) ValidateSpec(notebook.Notebook) error { return r.validateErr }

func (r *fakeRuntime) Recover(
	ctx context.Context,
	onRecovered func(notebookdriver.RecoveredHandle) func(string),
	onTerminal func(notebookdriver.RecoveredHandle, string),
) error {
	if r.recoverFn == nil {
		return nil
	}
	return r.recoverFn(ctx, onRecovered, onTerminal)
}

func (r *fakeRuntime) lastRequest() notebookdriver.StartRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started[len(r.started)-1]
}

type statusReport struct {
	projectID, name, status, endpoint, workDir, token string
	pid                                               int
	env, reason                                       string
}

func newTestDriver(t *testing.T, rt notebookdriver.Driver) (*Driver, chan statusReport) {
	t.Helper()
	reports := make(chan statusReport, 16)
	if fake, ok := rt.(*fakeRuntime); ok {
		t.Cleanup(fake.close)
	}
	d := &Driver{
		cfg: Config{
			NotebooksRoot: t.TempDir(),
			PortRange:     "18888-18899",
			ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
				reports <- statusReport{projectID, name, r.Status, r.Endpoint, r.WorkDir, r.Token, r.PID, r.Env, r.Reason}
				return nil
			},
		},
		driver:        rt,
		notebooks:     make(map[string]*activeNotebook),
		reservedPorts: make(map[int]struct{}),
	}
	return d, reports
}

func testSpec(projectID, name string) notebook.Notebook {
	return notebook.Notebook{
		Metadata: manifest.ObjectMeta{ProjectID: projectID, Name: name},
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

// awaitRunning reads the two reports of a start that succeeds.
func awaitRunning(t *testing.T, reports chan statusReport) (starting statusReport) {
	t.Helper()
	starting = awaitReport(t, reports)
	if starting.status != notebook.StatusStarting {
		t.Fatalf("first report = %+v, want starting", starting)
	}
	if r := awaitReport(t, reports); r.status != notebook.StatusRunning {
		t.Fatalf("second report = %+v, want running", r)
	}
	return starting
}

func TestProvisionVolumeCreatesWorkDir(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{})
	vol := &notebook.NotebookVolume{ID: "vol-1"}
	if err := d.ProvisionVolume(context.Background(), vol, testSpec("proj", "nb")); err != nil {
		t.Fatalf("ProvisionVolume: %v", err)
	}
	if _, err := os.Stat(vol.WorkDir); err != nil {
		t.Fatalf("work dir not created: %v", err)
	}
}

func TestProvisionVolumeRequiresID(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{})
	if err := d.ProvisionVolume(context.Background(), &notebook.NotebookVolume{}, testSpec("proj", "nb")); err == nil {
		t.Fatal("expected error for empty volume id")
	}
}

func TestDeprovisionVolumeRemovesWorkDir(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{})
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
	d, _ := newTestDriver(t, &fakeRuntime{})
	// DeprovisionVolume recomputes the target dir from vol.ID (not
	// vol.WorkDir), so the traversal payload belongs in ID.
	vol := &notebook.NotebookVolume{ID: "../outside"}
	if err := d.DeprovisionVolume(context.Background(), vol); err == nil {
		t.Fatal("expected path-traversal rejection")
	}
}

func TestStartReturnsFastThenReportsRunningAsync(t *testing.T) {
	rt := &fakeRuntime{}
	d, reports := newTestDriver(t, rt)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}

	srv, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if srv.Token == "" || srv.Endpoint == "" {
		t.Fatalf("unexpected placeholder server: %+v", srv)
	}

	r := awaitRunning(t, reports)
	if r.projectID != "proj" || r.name != "nb" {
		t.Fatalf("unexpected report target: %+v", r)
	}
	if r.pid != 4242 {
		t.Fatalf("pid = %d, want 4242", r.pid)
	}
}

func TestStartRejectsDuplicateActiveNotebook(t *testing.T) {
	rt := &fakeRuntime{block: make(chan struct{})}
	d, reports := newTestDriver(t, rt)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}

	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err == nil {
		t.Fatal("expected duplicate-start rejection")
	}
	close(rt.block)
	// The first Start's startAsync goroutine is still writing into vol.WorkDir
	// (t.TempDir()) until it reports running — without waiting for that
	// report, the goroutine can race t.TempDir()'s cleanup and intermittently
	// fail with "directory not empty".
	awaitRunning(t, reports)
}

// The local driver's gate is its backend's: docker and baremetal differ
// only there. A new volume is a host directory and needs nothing.
func TestValidateSpecIsTheBackends(t *testing.T) {
	want := errors.New("driver.docker.image is required")
	d, _ := newTestDriver(t, &fakeRuntime{validateErr: want})
	if err := d.ValidateSpec(testSpec("proj", "nb")); !errors.Is(err, want) {
		t.Fatalf("ValidateSpec() = %v, want the backend's error", err)
	}
	if err := d.ValidateNewVolume(testSpec("proj", "nb")); err != nil {
		t.Fatalf("ValidateNewVolume() = %v, want nil", err)
	}
}

func TestStartFailureReportsFailed(t *testing.T) {
	rt := &fakeRuntime{startErr: os.ErrPermission}
	d, reports := newTestDriver(t, rt)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}

	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	r := awaitReport(t, reports)
	if r.status != notebook.StatusFailed {
		t.Fatalf("status = %q, want failed", r.status)
	}
	if r.reason != os.ErrPermission.Error() {
		t.Fatalf("reason = %q, want the driver's start error", r.reason)
	}
}

func TestStopReleasesPortForReuse(t *testing.T) {
	rt := &fakeRuntime{}
	d, reports := newTestDriver(t, rt)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}

	srv, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	awaitRunning(t, reports)
	srv.ProjectID, srv.Name = "proj", "nb"

	d.mu.Lock()
	port := d.notebooks[notebookKey("proj", "nb")].port
	d.mu.Unlock()

	if err := d.Stop(context.Background(), srv); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if r := awaitReport(t, reports); r.status != notebook.StatusStopped {
		t.Fatalf("Stop report = %q, want stopped", r.status)
	}

	d.mu.Lock()
	_, stillReserved := d.reservedPorts[port]
	d.mu.Unlock()
	if stillReserved {
		t.Fatal("port still reserved after Stop")
	}
}

// The states of docs/architecture/execution-model.md, "State ownership": in
// each of them a stop leaves nothing running and is the last thing reported,
// as stopped even when the kill makes the workload exit with an error code.
func TestStopEndsTheNotebookInEveryState(t *testing.T) {
	pulling := make(chan struct{})
	for _, tc := range []struct {
		name    string
		prepare func(context.Context) error
		silent  bool
		reach   func(*fakeRuntime, chan statusReport)
		killed  bool
	}{
		{"being prepared", func(ctx context.Context) error {
			pulling <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}, false, func(*fakeRuntime, chan statusReport) { <-pulling }, false},
		{"being prepared, started all the same", func(ctx context.Context) error {
			pulling <- struct{}{}
			<-ctx.Done()
			return nil
		}, false, func(*fakeRuntime, chan statusReport) { <-pulling }, true},
		{"installing", nil, true, func(_ *fakeRuntime, reports chan statusReport) { awaitReport(t, reports) }, true},
		{"running", nil, false, func(_ *fakeRuntime, reports chan statusReport) { awaitRunning(t, reports) }, true},
		{"over", nil, false, func(rt *fakeRuntime, reports chan statusReport) {
			awaitRunning(t, reports)
			rt.lastRequest().OnExit(notebook.StatusFailed, "")
			awaitReport(t, reports)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &fakeRuntime{prepare: tc.prepare, silent: tc.silent}
			started, stoppedAt := func() int { rt.mu.Lock(); defer rt.mu.Unlock(); return len(rt.started) }, -1
			rt.onStop = func() {
				stoppedAt = started()
				if tc.killed {
					rt.lastRequest().OnExit(notebook.StatusFailed, "")
				}
			}
			d, reports := newTestDriver(t, rt)
			vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}
			if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
				t.Fatal(err)
			}
			tc.reach(rt, reports)
			if err := d.Stop(context.Background(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
				t.Fatal(err)
			}
			if len(reports) == 0 {
				t.Fatal("Stop returned without a report")
			}
			for len(reports) > 0 {
				if r := <-reports; r.status != notebook.StatusStopped {
					t.Fatalf("status = %q, want stopped", r.status)
				}
			}
			time.Sleep(50 * time.Millisecond)
			if len(reports) != 0 {
				t.Fatalf("reported after its stop: %+v", <-reports)
			}
			if n := started(); n != stoppedAt {
				t.Fatalf("%d started, the backend was stopped after %d", n, stoppedAt)
			}
		})
	}
}

func TestStaleOnExitCallbackIgnoredAfterRestart(t *testing.T) {
	rt := &fakeRuntime{}
	d, reports := newTestDriver(t, rt)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}
	d.cfg.PortRange = "18888-18888" // Force the replacement to reuse the old port.

	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	awaitRunning(t, reports) // gen 1

	req := rt.lastRequest()

	// Simulate the first instance exiting late (its OnExit fires after a
	// restart already replaced it in d.notebooks).
	if err := d.Stop(context.Background(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	awaitReport(t, reports) // stopped, even if the runtime's OnExit is delayed
	if _, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, ""); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	awaitRunning(t, reports) // gen 2

	// The stale gen-1 OnExit must not clobber gen-2's active registration.
	req.OnExit("exited", "")

	select {
	case r := <-reports:
		t.Fatalf("unexpected extra report from stale OnExit: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}

	d.mu.Lock()
	_, stillActive := d.notebooks[notebookKey("proj", "nb")]
	_, stillReserved := d.reservedPorts[req.Port]
	d.mu.Unlock()
	if !stillActive {
		t.Fatal("gen-2 notebook was removed by a stale gen-1 OnExit callback")
	}
	if !stillReserved {
		t.Fatal("replacement port reservation was released by stale OnExit")
	}
	if _, err := d.allocatePort(); err == nil {
		t.Fatal("replacement port was allocated a second time")
	}
}

// A port another socket holds through a wildcard address (the server's own
// listener on ":port", or a published container port) is never allocated,
// even though a loopback-only bind would succeed on macOS.
func TestAllocatePortSkipsPortHeldByWildcardListener(t *testing.T) {
	for _, network := range []string{"tcp", "tcp4", "tcp6"} {
		addr := ":0"
		if network == "tcp6" {
			addr = "[::]:0"
		}
		ln, err := net.Listen(network, addr)
		if err != nil {
			if network == "tcp6" {
				continue // no IPv6 on this host
			}
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		d, _ := newTestDriver(t, &fakeRuntime{})
		d.cfg.PortRange = fmt.Sprintf("%d-%d", port, port)
		if got, err := d.allocatePort(); err == nil {
			t.Errorf("%s wildcard listener on %d: allocatePort = %d, want no available port", network, port, got)
		}
		_ = ln.Close()
		if got, err := d.allocatePort(); err != nil || got != port {
			t.Errorf("%s: after close allocatePort = %d, %v; want %d", network, got, err, port)
		}
	}
}

func TestParsePortRangeInvalid(t *testing.T) {
	cases := []string{"", "abc", "100", "200-100"}
	for _, c := range cases {
		if _, _, err := parsePortRange(c); err == nil {
			t.Fatalf("parsePortRange(%q): expected error", c)
		}
	}
}

func TestRecoverReattachesRunningNotebook(t *testing.T) {
	rt := &fakeRuntime{}
	rt.recoverFn = func(_ context.Context, onRecovered func(notebookdriver.RecoveredHandle) func(string), _ func(notebookdriver.RecoveredHandle, string)) error {
		onRecovered(notebookdriver.RecoveredHandle{ProjectID: "proj", Name: "nb", RuntimeName: "proj__nb", Port: 18890})
		return nil
	}
	d, _ := newTestDriver(t, rt)

	if err := d.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	d.mu.Lock()
	_, active := d.notebooks[notebookKey("proj", "nb")]
	_, portReserved := d.reservedPorts[18890]
	d.mu.Unlock()
	if !active {
		t.Fatal("recovered notebook not registered as active")
	}
	if !portReserved {
		t.Fatal("recovered notebook's port not reserved")
	}
}

// A notebook that Piper finds after a restart may still be installing: it is
// running when it answers, and not before.
func TestRecoveredNotebookRunsWhenItAnswers(t *testing.T) {
	d, reports := newTestDriver(t, nil)
	port, err := d.allocatePort()
	if err != nil {
		t.Fatal(err)
	}
	rt := &fakeRuntime{recoverFn: func(_ context.Context, onRecovered func(notebookdriver.RecoveredHandle) func(string), _ func(notebookdriver.RecoveredHandle, string)) error {
		onRecovered(notebookdriver.RecoveredHandle{ProjectID: "proj", Name: "nb", RuntimeName: "proj__nb", Port: port})
		return nil
	}}
	t.Cleanup(rt.close)
	d.driver = rt
	if err := d.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-reports:
		t.Fatalf("reported %+v before the server answered", r)
	case <-time.After(700 * time.Millisecond):
	}
	rt.serve(port)
	if r := awaitReport(t, reports); r.status != notebook.StatusRunning {
		t.Fatalf("status = %q, want running", r.status)
	}
	if err := d.Stop(context.Background(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatal(err)
	}
}

// A failed install is told by the last line of the log, without the token.
func TestExitWhileInstallingReportsTheLastLine(t *testing.T) {
	rt := &fakeRuntime{silent: true}
	d, reports := newTestDriver(t, rt)
	vol := &notebook.NotebookVolume{ID: "vol-1", WorkDir: t.TempDir()}
	srv, err := d.Start(context.Background(), testSpec("proj", "nb"), vol, "")
	if err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports)
	rt.lastRequest().OnExit(notebook.StatusFailed, "ERROR: no jupyterlab for "+srv.Token)
	r := awaitReport(t, reports)
	if r.status != notebook.StatusFailed || !strings.Contains(r.reason, "ERROR: no jupyterlab") || strings.Contains(r.reason, srv.Token) {
		t.Fatalf("report = %+v", r)
	}
}

func TestRecoverNoopWhenDriverNotRecoverable(t *testing.T) {
	d, _ := newTestDriver(t, &nonRecoverableRuntime{})
	if err := d.Recover(context.Background()); err != nil {
		t.Fatalf("Recover on non-recoverable driver: %v", err)
	}
}

type nonRecoverableRuntime struct{}

func (nonRecoverableRuntime) ValidateSpec(notebook.Notebook) error { return nil }

func (nonRecoverableRuntime) Start(context.Context, notebookdriver.StartRequest) (*notebookdriver.StartedHandle, error) {
	return &notebookdriver.StartedHandle{}, nil
}
func (nonRecoverableRuntime) Logs(context.Context, string, string, bool, func(workloadlog.Line) error) error {
	return nil
}
func (nonRecoverableRuntime) RemoveLog(string) error             { return nil }
func (nonRecoverableRuntime) Stop(context.Context, string) error { return nil }

func TestRecoveredNotebookLateExitKeepsReplacementPort(t *testing.T) {
	rt := &fakeRuntime{}
	var lateExit func(string)
	rt.recoverFn = func(_ context.Context, recovered func(notebookdriver.RecoveredHandle) func(string), _ func(notebookdriver.RecoveredHandle, string)) error {
		lateExit = recovered(notebookdriver.RecoveredHandle{ProjectID: "proj", Name: "nb", Port: 18888})
		return nil
	}
	d, reports := newTestDriver(t, rt)
	d.cfg.PortRange = "18888-18888"
	if err := d.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := d.Stop(context.Background(), &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports)
	if _, err := d.Start(context.Background(), testSpec("proj", "other"), &notebook.NotebookVolume{WorkDir: t.TempDir()}, ""); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports)
	lateExit(notebook.StatusStopped)
	if _, err := d.allocatePort(); err == nil {
		t.Fatal("late recovered exit released another notebook's port")
	}
}

// The server prints its start arguments, so its token must not reach the log, nor
// may the values of its env. The backends hand out what it printed.
func TestNotebookLogHidesTokenAndEnv(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{printed: []string{"started with tok-1234567890", "logging in with hunter2-secret", "ready"}})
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
