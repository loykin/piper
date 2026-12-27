package localdriver

import (
	"context"
	"errors"
	"github.com/loykin/piper/internal/workloadlog"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	servingdriver "github.com/loykin/piper/internal/serving/servingdriver"
)

// fakeRuntime is a fake servingdriver.Driver, mirroring
// internal/notebook/dispatch/localdriver's fakeRuntime pattern so the two-phase
// async deploy/health-check/report contract can be exercised without a real
// docker/process backend.
type fakeRuntime struct {
	mu       sync.Mutex
	deploy   func(context.Context) error // the start itself, e.g. an image pull
	onStop   func()
	deployed []servingdriver.DeployRequest
	endpoint string // returned by Deploy; a real httptest server URL for health-check tests
	stopErr  error
	printed  []string // the workload's log
	// modelDir, when set, is where the backend serves the model folder
	// (docker: the container mount); empty serves the host folder.
	modelDir    string
	validateErr error

	recoverFn func(ctx context.Context, onRecovered func(servingdriver.RecoveredHandle) func(string), onTerminal func(servingdriver.RecoveredHandle, string)) error
}

func (r *fakeRuntime) Deploy(ctx context.Context, req servingdriver.DeployRequest) (string, error) {
	if r.deploy != nil {
		if err := r.deploy(ctx); err != nil {
			return "", err
		}
	}
	r.mu.Lock()
	r.deployed = append(r.deployed, req)
	ep := r.endpoint
	r.mu.Unlock()
	if ep == "" {
		ep = "http://127.0.0.1:1" // deliberately unreachable, for tests that don't care about health
	}
	return ep, nil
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
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopErr
}

func (r *fakeRuntime) ValidateSpec(manifest.DriverSpec) error { return r.validateErr }

func (r *fakeRuntime) ModelDir(hostDir string) string {
	if r.modelDir != "" {
		return r.modelDir
	}
	return hostDir
}

func (r *fakeRuntime) Recover(
	ctx context.Context,
	onRecovered func(servingdriver.RecoveredHandle) func(string),
	onTerminal func(servingdriver.RecoveredHandle, string),
) error {
	if r.recoverFn == nil {
		return nil
	}
	return r.recoverFn(ctx, onRecovered, onTerminal)
}

func (r *fakeRuntime) lastRequest() servingdriver.DeployRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deployed[len(r.deployed)-1]
}

type statusReport struct {
	projectID, name, status, endpoint string
}

func newTestDriver(t *testing.T, rt servingdriver.Driver, healthTimeout time.Duration) (*Driver, chan statusReport) {
	t.Helper()
	reports := make(chan statusReport, 16)
	d := &Driver{
		cfg: Config{
			HealthCheckTimeout: healthTimeout,
			ReportStatus: func(projectID, name, status, _, endpoint string) error {
				reports <- statusReport{projectID, name, status, endpoint}
				return nil
			},
		},
		driver:   rt,
		services: make(map[string]*activeService),
	}
	return d, reports
}

func testSpec(projectID, name string, port int) serving.ModelService {
	return serving.ModelService{
		Metadata: manifest.ObjectMeta{ProjectID: projectID, Name: name},
		Spec: serving.ModelServiceSpec{
			Run: serving.ModelServiceRun{Command: []string{"serve"}, Port: port},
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

func TestDeployRejectsEmptyCommand(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{}, time.Second)
	spec := testSpec("proj", "svc", 8080)
	spec.Spec.Run.Command = nil
	if _, err := d.Deploy(context.Background(), spec, artifactResolved(), ""); err == nil {
		t.Fatal("expected error for empty command")
	}
}

func TestDeployRejectsMissingPort(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{}, time.Second)
	spec := testSpec("proj", "svc", 0)
	if _, err := d.Deploy(context.Background(), spec, artifactResolved(), ""); err == nil {
		t.Fatal("expected error for missing port")
	}
}

// The local driver's gate is its backend's: docker and baremetal differ
// only there.
func TestValidateSpecIsTheBackends(t *testing.T) {
	want := errors.New("driver.docker.image is required")
	d, _ := newTestDriver(t, &fakeRuntime{validateErr: want}, time.Second)
	if err := d.ValidateSpec(testSpec("proj", "svc", 8080)); !errors.Is(err, want) {
		t.Fatalf("ValidateSpec() = %v, want the backend's error", err)
	}
}

// PIPER_MODEL_DIR is where the backend serves the folder; the backend still
// gets the host folder to mount.
func TestDeployUsesTheBackendsModelDir(t *testing.T) {
	rt := &fakeRuntime{modelDir: servingdriver.ContainerModelDir}
	d, reports := newTestDriver(t, rt, 10*time.Millisecond)
	rt.stopErr = errors.New("not running") // so that the failed health check is reported at once
	model := artifactResolved()
	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), model, ""); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports)
	req := rt.lastRequest()
	if req.ModelDir != model.HostDir {
		t.Fatalf("ModelDir = %q, want %q", req.ModelDir, model.HostDir)
	}
	if got := req.Env["PIPER_MODEL_DIR"]; got != servingdriver.ContainerModelDir {
		t.Fatalf("PIPER_MODEL_DIR = %q", got)
	}
}

func TestDeployReturnsFastWithStartingThenReportsRunning(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()

	rt := &fakeRuntime{endpoint: healthy.URL}
	d, reports := newTestDriver(t, rt, time.Second)

	svc, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), "yaml-body")
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if svc.Status != serving.StatusStarting {
		t.Fatalf("Status = %q, want starting", svc.Status)
	}
	if svc.Endpoint == "" || svc.YAML != "yaml-body" {
		t.Fatalf("unexpected placeholder service: %+v", svc)
	}

	r := awaitReport(t, reports)
	if r.status != serving.StatusRunning {
		t.Fatalf("status = %q, want running", r.status)
	}
	if r.projectID != "proj" || r.name != "svc" {
		t.Fatalf("unexpected report target: %+v", r)
	}

	req := rt.lastRequest()
	if req.RuntimeName != "proj__svc" {
		t.Fatalf("RuntimeName = %q, want proj__svc", req.RuntimeName)
	}
	if want := map[string]string{"PIPER_MODEL_DIR": "/models/proj", "PIPER_SERVICE_NAME": "svc", "PIPER_SERVICE_PORT": "8080"}; !maps.Equal(req.Env, want) {
		t.Fatalf("env = %v, want %v", req.Env, want)
	}
}

func TestDeployRejectsDuplicateActiveService(t *testing.T) {
	rt := &fakeRuntime{}
	d, _ := newTestDriver(t, rt, time.Second)

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
		t.Fatalf("first Deploy: %v", err)
	}
	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8081), artifactResolved(), ""); err == nil {
		t.Fatal("expected duplicate-deploy rejection")
	}
}

func TestHealthCheckFailureReportsFailedAfterStop(t *testing.T) {
	rt := &fakeRuntime{endpoint: "http://127.0.0.1:1"} // nothing listening; health check always fails
	d, reports := newTestDriver(t, rt, 300*time.Millisecond)

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
		t.Fatalf("Deploy: %v", err)
	}

	// The health-check goroutine calls driver.Stop, which (on the fake) does
	// not itself trigger OnExit — production drivers trigger OnExit from
	// their own exit-watcher goroutine once the process/container actually
	// exits. Since the fake never calls OnExit, exercise the "Stop errored"
	// branch instead, which reports failed synchronously.
	rt.mu.Lock()
	rt.stopErr = context.DeadlineExceeded
	rt.mu.Unlock()

	r := awaitReport(t, reports)
	if r.status != serving.StatusFailed {
		t.Fatalf("status = %q, want failed", r.status)
	}
}

func TestHealthCheckFailureSetsExitAsFailedForLaterOnExit(t *testing.T) {
	rt := &fakeRuntime{endpoint: "http://127.0.0.1:1"}
	// iprocess.WaitReady sleeps in a fixed 500ms poll interval regardless of
	// how short the configured timeout is, so it always takes >=500ms to
	// give up; wait comfortably past that before asserting exitAs was set.
	d, reports := newTestDriver(t, rt, 50*time.Millisecond)

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
		t.Fatalf("Deploy: %v", err)
	}

	// Stop succeeds (fakeRuntime.stopErr is unset): no synchronous report.
	// The real driver would now fire OnExit asynchronously once the
	// process/container actually exits; simulate that directly and confirm
	// it reports "failed" (via the exitAs override), not the raw "stopped"
	// exit status a plain Stop would normally produce.
	expectNoReport(t, reports, 900*time.Millisecond)

	req := rt.lastRequest()
	req.OnExit("stopped", "")

	r := awaitReport(t, reports)
	if r.status != serving.StatusFailed {
		t.Fatalf("status = %q, want failed (exitAs override), got report: %+v", r.status, r)
	}
}

// A start that fails is the driver's to report; Deploy has returned by then.
func TestDeployFailureReportsFailed(t *testing.T) {
	rt := &fakeRuntime{deploy: func(context.Context) error { return errors.New("no such image") }}
	d, reports := newTestDriver(t, rt, time.Second)
	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
		t.Fatal(err)
	}
	if r := awaitReport(t, reports); r.status != serving.StatusFailed {
		t.Fatalf("status = %q, want failed", r.status)
	}
}

// The states of docs/architecture/execution-model.md, "State ownership": in
// each of them a stop leaves nothing running and is the last thing reported.
func TestStopEndsTheServiceInEveryState(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer healthy.Close()
	pulling := make(chan struct{})
	for _, tc := range []struct {
		name    string
		prepare func(context.Context) error
		reach   func(*fakeRuntime, chan statusReport)
	}{
		{"being prepared", func(ctx context.Context) error {
			pulling <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}, func(*fakeRuntime, chan statusReport) { <-pulling }},
		{"being prepared, started all the same", func(ctx context.Context) error {
			pulling <- struct{}{}
			<-ctx.Done()
			return nil
		}, func(*fakeRuntime, chan statusReport) { <-pulling }},
		{"running", nil, func(_ *fakeRuntime, reports chan statusReport) { awaitReport(t, reports) }},
		{"over", nil, func(rt *fakeRuntime, reports chan statusReport) {
			awaitReport(t, reports)
			rt.lastRequest().OnExit(serving.StatusFailed, "")
			awaitReport(t, reports)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &fakeRuntime{endpoint: healthy.URL, deploy: tc.prepare}
			started, stoppedAt := func() int { rt.mu.Lock(); defer rt.mu.Unlock(); return len(rt.deployed) }, -1
			rt.onStop = func() { stoppedAt = started() }
			d, reports := newTestDriver(t, rt, time.Second)
			if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
				t.Fatal(err)
			}
			tc.reach(rt, reports)
			if err := d.Stop(context.Background(), &serving.Service{ProjectID: "proj", Name: "svc"}); err != nil {
				t.Fatal(err)
			}
			if len(reports) == 0 {
				t.Fatal("Stop returned without a report")
			}
			for len(reports) > 0 {
				if r := <-reports; r.status != serving.StatusStopped {
					t.Fatalf("status = %q, want stopped", r.status)
				}
			}
			expectNoReport(t, reports, 50*time.Millisecond)
			if n := started(); n != stoppedAt {
				t.Fatalf("%d started, the backend was stopped after %d", n, stoppedAt)
			}
		})
	}
}

func TestStopDelegatesToRuntimeUsingRuntimeName(t *testing.T) {
	rt := &fakeRuntime{}
	d, _ := newTestDriver(t, rt, time.Second)

	if err := d.Stop(context.Background(), &serving.Service{ProjectID: "proj", Name: "svc"}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestStaleOnExitCallbackIgnoredAfterRedeploy(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()

	rt := &fakeRuntime{endpoint: healthy.URL}
	d, reports := newTestDriver(t, rt, time.Second)

	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
		t.Fatalf("first Deploy: %v", err)
	}
	awaitReport(t, reports) // running report for gen 1
	firstReq := rt.lastRequest()

	// Stop must release the slot even when the runtime's exit callback is
	// delayed until after the replacement starts (the real Restart flow).
	if err := d.Stop(context.Background(), &serving.Service{ProjectID: "proj", Name: "svc"}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if r := awaitReport(t, reports); r.status != serving.StatusStopped {
		t.Fatalf("Stop reported %q, want stopped", r.status)
	}
	if _, err := d.Deploy(context.Background(), testSpec("proj", "svc", 8080), artifactResolved(), ""); err != nil {
		t.Fatalf("second Deploy: %v", err)
	}
	awaitReport(t, reports) // running report for gen 2

	// The stale gen-1 OnExit must not clobber gen-2's active registration.
	firstReq.OnExit("stopped", "")
	expectNoReport(t, reports, 200*time.Millisecond)

	d.mu.Lock()
	_, stillActive := d.services[serviceKey("proj", "svc")]
	d.mu.Unlock()
	if !stillActive {
		t.Fatal("gen-2 service was removed by a stale gen-1 OnExit callback")
	}
}

func TestStopFailureKeepsServiceActive(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	rt := &fakeRuntime{endpoint: healthy.URL, stopErr: errors.New("stop failed")}
	d, reports := newTestDriver(t, rt, time.Second)
	spec := testSpec("proj", "svc", 8080)
	if _, err := d.Deploy(context.Background(), spec, artifactResolved(), ""); err != nil {
		t.Fatal(err)
	}
	awaitReport(t, reports)
	if err := d.Stop(context.Background(), &serving.Service{ProjectID: "proj", Name: "svc"}); err == nil {
		t.Fatal("expected stop failure")
	}
	if _, err := d.Deploy(context.Background(), spec, artifactResolved(), ""); err == nil {
		t.Fatal("failed Stop must not allow a duplicate deployment")
	}
}

func TestRecoverReattachesRunningService(t *testing.T) {
	rt := &fakeRuntime{}
	rt.recoverFn = func(_ context.Context, onRecovered func(servingdriver.RecoveredHandle) func(string), _ func(servingdriver.RecoveredHandle, string)) error {
		onRecovered(servingdriver.RecoveredHandle{ProjectID: "proj", Name: "svc", RuntimeName: "proj__svc", Port: 8080})
		return nil
	}
	d, reports := newTestDriver(t, rt, time.Second)

	if err := d.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	r := awaitReport(t, reports)
	if r.status != serving.StatusRunning {
		t.Fatalf("status = %q, want running", r.status)
	}

	d.mu.Lock()
	_, active := d.services[serviceKey("proj", "svc")]
	d.mu.Unlock()
	if !active {
		t.Fatal("recovered service not registered as active")
	}
}

func TestRecoverNoopWhenDriverNotRecoverable(t *testing.T) {
	d, _ := newTestDriver(t, &nonRecoverableRuntime{}, time.Second)
	if err := d.Recover(context.Background()); err != nil {
		t.Fatalf("Recover on non-recoverable driver: %v", err)
	}
}

type nonRecoverableRuntime struct{}

func (nonRecoverableRuntime) ValidateSpec(manifest.DriverSpec) error { return nil }
func (nonRecoverableRuntime) ModelDir(hostDir string) string         { return hostDir }

func (nonRecoverableRuntime) Deploy(context.Context, servingdriver.DeployRequest) (string, error) {
	return "", nil
}
func (nonRecoverableRuntime) Logs(context.Context, string, string, bool, func(workloadlog.Line) error) error {
	return nil
}
func (nonRecoverableRuntime) RemoveLog(string) error             { return nil }
func (nonRecoverableRuntime) Stop(context.Context, string) error { return nil }

func artifactResolved() serving.ResolvedModel {
	return serving.ResolvedModel{ModelPlan: serving.ModelPlan{HostDir: "/models/proj"}}
}
