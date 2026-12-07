package run

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/statsstore"
)

// injectProjectContext is a test middleware that injects a project context with admin role.
func injectProjectContext(id string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{
			ID:   id,
			Role: security.ProjectRoleAdmin,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// fakeRuns is a run and step repository double. Unused methods of the
// embedded interfaces are never called by the handler.
type fakeRuns struct {
	Repository
	StepRepository

	run       *Run
	steps     []*Step
	runs      []*Run
	runsSteps map[string][]*Step

	listFilter       RunFilter
	experimentFilter ExperimentFilter
	experiments      []ExperimentSummary
}

func (f *fakeRuns) Get(_ context.Context, _, id string) (*Run, error) {
	if f.run == nil || f.run.ID != id {
		return nil, nil
	}
	return f.run, nil
}

func (f *fakeRuns) List(_ context.Context, _ string, filter RunFilter) ([]*Run, error) {
	f.listFilter = filter
	return f.runs, nil
}

func (f *fakeRuns) Count(context.Context, string, RunFilter) (int, error) { return len(f.runs), nil }

func (f *fakeRuns) ListExperiments(_ context.Context, _ string, filter ExperimentFilter) ([]ExperimentSummary, int, error) {
	f.experimentFilter = filter
	return f.experiments, len(f.experiments), nil
}

func (f *fakeRuns) ListByRuns(context.Context, string, []string) (map[string][]*Step, error) {
	return f.runsSteps, nil
}

// List of steps shadows Repository.List by name, so steps go through
// stepList.
type fakeSteps struct {
	StepRepository
	runs *fakeRuns
}

func (f fakeSteps) List(context.Context, string, string) ([]*Step, error) { return f.runs.steps, nil }

func (f fakeSteps) ListByRuns(ctx context.Context, projectID string, ids []string) (map[string][]*Step, error) {
	return f.runs.ListByRuns(ctx, projectID, ids)
}

type fakeLogs struct {
	statsstore.LogBackend
	query func(statsstore.LogQuery) (statsstore.LogPage, error)
}

func (f fakeLogs) QueryLogs(_ context.Context, q statsstore.LogQuery) (statsstore.LogPage, error) {
	if f.query == nil {
		return statsstore.LogPage{}, nil
	}
	return f.query(q)
}

type fakeMetrics struct {
	statsstore.MetricBackend
	query func(statsstore.MetricQuery) (statsstore.MetricPage, error)
}

func (f fakeMetrics) QueryMetrics(_ context.Context, q statsstore.MetricQuery) (statsstore.MetricPage, error) {
	return f.query(q)
}

type closeNotifyRecorder struct {
	*httptest.ResponseRecorder
}

func (r *closeNotifyRecorder) CloseNotify() <-chan bool {
	return make(chan bool)
}

// newTestRouter mounts the handler for project test-proj over runs with
// default lifecycle functions; deps overrides them.
func newTestRouter(runs *fakeRuns, deps HandlerDeps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	deps.Runs = runs
	deps.Steps = fakeSteps{runs: runs}
	if deps.Stats == nil {
		deps.Stats = statsstore.NewStore(fakeLogs{}, nil, statsstore.Capabilities{}, nil)
	}
	if deps.Submit == nil {
		deps.Submit = func(context.Context, string, string, SubmitRequest) (string, error) { return "run-1", nil }
	}
	if deps.Sweep == nil {
		deps.Sweep = func(_ context.Context, _ string, req SweepRequest) (SweepResponse, error) {
			return SweepResponse{Experiment: req.Experiment}, nil
		}
	}
	if deps.Cancel == nil {
		deps.Cancel = func(context.Context, string, string) error { return nil }
	}
	if deps.Rerun == nil {
		deps.Rerun = func(context.Context, string, string, bool) (string, error) { return "run-2", nil }
	}
	if deps.RetryStep == nil {
		deps.RetryStep = func(context.Context, string, string, string) (string, error) { return "run-3", nil }
	}
	router := gin.New()
	NewHandler(deps).RegisterRoutes(router.Group("", injectProjectContext("test-proj")))
	return router
}

func knownRun(status string) *fakeRuns {
	return &fakeRuns{run: &Run{ID: "run-1", ProjectID: "test-proj", Status: status}}
}

func TestGetLogsReturnsOpaqueNextCursorWithoutChangingArrayBody(t *testing.T) {
	logQuery := statsstore.LogQuery{ProjectID: "test-proj", RunID: "run-1", StepName: "train"}
	cursor, next := statsstore.CursorForLogQuery(7, logQuery), statsstore.CursorForLogQuery(8, logQuery)
	logs := fakeLogs{query: func(q statsstore.LogQuery) (statsstore.LogPage, error) {
		if q.Cursor != cursor || q.Limit != 1 || q.ProjectID != "test-proj" {
			t.Fatalf("query = %+v", q)
		}
		return statsstore.LogPage{Lines: []statsstore.LogLine{{ID: 8}}, NextCursor: next}, nil
	}}
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{Stats: statsstore.NewStore(logs, nil, statsstore.Capabilities{}, nil)})

	rec := httptest.NewRecorder()
	path := "/runs/run-1/steps/train/logs?cursor=" + cursor + "&limit=1"
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Next-Cursor") != next {
		t.Fatalf("status=%d next=%q body=%s", rec.Code, rec.Header().Get("X-Next-Cursor"), rec.Body.String())
	}
	if !strings.HasPrefix(rec.Body.String(), "[") {
		t.Fatalf("legacy array response changed: %s", rec.Body.String())
	}
}

func TestGetLogsMapsStatsBackendErrorToRetryable503(t *testing.T) {
	logs := fakeLogs{query: func(statsstore.LogQuery) (statsstore.LogPage, error) {
		return statsstore.LogPage{}, fmt.Errorf("clickhouse timed out")
	}}
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{Stats: statsstore.NewStore(logs, nil, statsstore.Capabilities{}, nil)})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"stats_backend_unavailable"`) || strings.Contains(rec.Body.String(), "clickhouse") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// A run's sub-resources answer 404 for a run that is not in the project,
// like the run itself.
func TestRunSubResourcesOfAnUnknownRunAreNotFound(t *testing.T) {
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{})
	for _, path := range []string{
		"/runs/other", "/runs/other/steps", "/runs/other/steps/train/logs", "/runs/other/steps/train/logs/stream",
		"/runs/other/metrics", "/runs/other/artifacts", "/runs/other/artifacts/train/model/w.bin",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestStatsCapabilitiesReportTheMembersBackend(t *testing.T) {
	router := newTestRouter(&fakeRuns{}, HandlerDeps{Stats: statsstore.NewStore(fakeLogs{}, nil, statsstore.Capabilities{TimeRange: true, MetricKeyFilter: true}, nil)})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stats/capabilities", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"metric_key_filter":true`) || !strings.Contains(rec.Body.String(), `"healthy":true`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStreamLogsUsesDistinctStructuredStatsErrorEvent(t *testing.T) {
	logs := fakeLogs{query: func(statsstore.LogQuery) (statsstore.LogPage, error) {
		return statsstore.LogPage{}, fmt.Errorf("backend down\nignored: true")
	}}
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{Stats: statsstore.NewStore(logs, nil, statsstore.Capabilities{}, nil)})

	rec := &closeNotifyRecorder{ResponseRecorder: httptest.NewRecorder()}
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs/stream", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "event: stats_error\n") || strings.Contains(body, "event: error\n") {
		t.Fatalf("unexpected SSE event: %q", body)
	}
	if !strings.Contains(body, `"code":"stats_backend_unavailable"`) || !strings.Contains(body, `"message":"statistics backend unavailable"`) || strings.Contains(body, `ignored`) {
		t.Fatalf("stats error payload is not structured JSON: %q", body)
	}
}

func TestStreamLogsResumesFromLastEventIDAndEmitsIDs(t *testing.T) {
	logQuery := statsstore.LogQuery{ProjectID: "test-proj", RunID: "run-1", StepName: "train"}
	resume := statsstore.CursorForLogQuery(42, logQuery)
	var firstCursor string
	queries := 0
	logs := fakeLogs{query: func(q statsstore.LogQuery) (statsstore.LogPage, error) {
		queries++
		if queries == 1 {
			firstCursor = q.Cursor
			return statsstore.LogPage{Lines: []statsstore.LogLine{{ID: 43, Line: "next"}}}, nil
		}
		return statsstore.LogPage{}, nil
	}}
	router := newTestRouter(knownRun(StatusSuccess), HandlerDeps{Stats: statsstore.NewStore(logs, nil, statsstore.Capabilities{}, nil)})

	rec := &closeNotifyRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs/stream", nil)
	req.Header.Set("Last-Event-ID", resume)
	router.ServeHTTP(rec, req)
	if firstCursor != resume {
		t.Fatalf("first cursor = %q, want the Last-Event-ID %q", firstCursor, resume)
	}
	if !strings.Contains(rec.Body.String(), "id: "+statsstore.CursorForLogQuery(43, logQuery)+"\ndata:") {
		t.Fatalf("SSE log frame has no resume ID: %q", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "event: done\ndata: {\"status\":\"success\"}") {
		t.Fatalf("SSE stream did not end with done: %q", rec.Body.String())
	}
}

func TestGetMetricsReturnsCursorPageWithLegacyArrayBody(t *testing.T) {
	next := statsstore.CursorForMetricQuery(2, statsstore.MetricQuery{ProjectID: "test-proj", RunID: "run-1", StepName: "train", Keys: []string{"loss"}})
	metrics := fakeMetrics{query: func(q statsstore.MetricQuery) (statsstore.MetricPage, error) {
		if q.RunID != "run-1" || q.StepName != "train" || len(q.Keys) != 1 || q.Keys[0] != "loss" || q.Limit != 1 {
			t.Fatalf("query = %+v", q)
		}
		return statsstore.MetricPage{Points: []statsstore.MetricPoint{{ID: 2, Key: "loss"}}, NextCursor: next}, nil
	}}
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{Stats: statsstore.NewStore(fakeLogs{}, metrics, statsstore.Capabilities{}, nil)})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/metrics?step=train&key=loss&limit=1", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Next-Cursor") != next || !strings.HasPrefix(rec.Body.String(), "[") {
		t.Fatalf("status=%d next=%q body=%s", rec.Code, rec.Header().Get("X-Next-Cursor"), rec.Body.String())
	}
}

func TestListExperimentsUsesBoundedRepositoryAggregate(t *testing.T) {
	runs := &fakeRuns{experiments: []ExperimentSummary{{Name: "sweep-a", Runs: 3}}}
	router := newTestRouter(runs, HandlerDeps{})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/experiments?name=sweep&limit=10&offset=20", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("status=%d total=%q body=%s", rec.Code, rec.Header().Get("X-Total-Count"), rec.Body.String())
	}
	if got := runs.experimentFilter; got.Name != "sweep" || got.Limit != 10 || got.Offset != 20 {
		t.Fatalf("filter = %+v", got)
	}
}

// ── metric filter ─────────────────────────────────────────────────────────────

func TestListRunsMetricFilterPassedToRepo(t *testing.T) {
	runs := &fakeRuns{}
	router := newTestRouter(runs, HandlerDeps{})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs?experiment=sweep-1&metric_step=train&metric_key=accuracy&metric_order=asc", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "[]" {
		t.Fatalf("status = %d body=%s, want 200 []", rec.Code, rec.Body.String())
	}
	if f := runs.listFilter; f.MetricStep != "train" || f.MetricKey != "accuracy" || f.MetricOrder != "asc" || f.Experiment != "sweep-1" {
		t.Errorf("filter = %+v", f)
	}
}

// ── sweep ─────────────────────────────────────────────────────────────────────

func TestCreateSweep_Success(t *testing.T) {
	var gotReq SweepRequest
	var gotProject string
	router := newTestRouter(&fakeRuns{}, HandlerDeps{
		Sweep: func(_ context.Context, projectID string, req SweepRequest) (SweepResponse, error) {
			gotReq, gotProject = req, projectID
			return SweepResponse{Experiment: req.Experiment, RunIDs: []string{"r1", "r2"}}, nil
		},
	})

	body := `{"yaml":"metadata:\n  name: train\n","experiment":"lr-sweep","runs":[{"params":{"lr":0.01}},{"params":{"lr":0.1}}]}`
	req := httptest.NewRequest(http.MethodPost, "/experiments", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if gotReq.Experiment != "lr-sweep" || len(gotReq.Runs) != 2 || gotProject != "test-proj" {
		t.Errorf("sweep request = %+v project=%q", gotReq, gotProject)
	}
	if rec.Body.String() != `{"experiment":"lr-sweep","run_ids":["r1","r2"]}` {
		t.Errorf("unexpected body: %s", rec.Body.String())
	}
}

func TestCreateSweepRejectsIncompleteRequests(t *testing.T) {
	router := newTestRouter(&fakeRuns{}, HandlerDeps{})
	for _, body := range []string{
		`{"yaml":"...","runs":[{"params":{"lr":0.01}}]}`,
		`{"yaml":"...","experiment":"lr-sweep","runs":[]}`,
		`{"experiment":"lr-sweep","runs":[{"params":{"lr":0.01}}]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/experiments", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestListRunsPipelineNameQuery(t *testing.T) {
	runs := &fakeRuns{}
	router := newTestRouter(runs, HandlerDeps{})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs?pipeline_name=train&status=success&experiment=exp-v2", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if f := runs.listFilter; f.PipelineName != "train" || f.Status != "success" || f.Experiment != "exp-v2" {
		t.Fatalf("filter = %+v", f)
	}
}

func TestListRunsScheduleFilterAndIncludeSteps(t *testing.T) {
	runs := &fakeRuns{
		runs: []*Run{{ID: "run-1", ProjectID: "test-proj", ScheduleID: "sch-1", PipelineName: "train", Status: StatusSuccess,
			PipelineYAML: "metadata:\n  name: train\n  version: 3\n"}},
		runsSteps: map[string][]*Step{
			"run-1": {{RunID: "run-1", StepName: "fit", Status: "done", Attempts: 1}},
		},
	}
	router := newTestRouter(runs, HandlerDeps{})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs?schedule_id=sch-1&include_steps=true&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if runs.listFilter.ScheduleID != "sch-1" || rec.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("filter = %+v total=%q", runs.listFilter, rec.Header().Get("X-Total-Count"))
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"steps":[{`) || !strings.Contains(body, `"id":"run-1"`) || !strings.Contains(body, `"pipeline_version":3`) {
		t.Fatalf("response = %s", body)
	}
}

func TestListRunsDefaultOmitsSteps(t *testing.T) {
	runs := &fakeRuns{
		runs:      []*Run{{ID: "run-1", ProjectID: "test-proj", PipelineName: "train", Status: StatusSuccess}},
		runsSteps: map[string][]*Step{"run-1": {{RunID: "run-1", StepName: "fit"}}},
	}
	router := newTestRouter(runs, HandlerDeps{})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"steps"`) {
		t.Fatalf("response should omit steps by default: %s", rec.Body.String())
	}
}

func TestGetRunRedactsAndAlwaysListsSteps(t *testing.T) {
	runs := &fakeRuns{run: &Run{ID: "run-1", ProjectID: "test-proj", Status: StatusRunning, PipelineYAML: "env:\n  password: hunter2\n"}}
	router := newTestRouter(runs, HandlerDeps{})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1", nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "hunter2") || !strings.Contains(rec.Body.String(), `"steps":[]`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCreateRunPassesExperimentAndIdempotencyKey(t *testing.T) {
	var got SubmitRequest
	var gotKey, gotProject string
	router := newTestRouter(&fakeRuns{}, HandlerDeps{
		Submit: func(_ context.Context, projectID, key string, req SubmitRequest) (string, error) {
			got, gotKey, gotProject = req, key, projectID
			return "run-1", nil
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/runs", strings.NewReader(`{"yaml":"metadata:\n  name: train\n","experiment":"exp-v2"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "request-123")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated || rec.Body.String() != `{"run_id":"run-1"}` {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got.Experiment != "exp-v2" || gotProject != "test-proj" {
		t.Fatalf("request = %+v project=%q", got, gotProject)
	}
	if gotKey != "request-123" || rec.Header().Get("Idempotency-Key") != "request-123" {
		t.Fatalf("idempotency key request=%q response=%q", gotKey, rec.Header().Get("Idempotency-Key"))
	}
}

func TestCancelRunUsesCancelDependency(t *testing.T) {
	canceled := ""
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{
		Cancel: func(_ context.Context, _, runID string) error {
			canceled = runID
			return nil
		},
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/runs/run-1/cancel", nil))
	if rec.Code != http.StatusOK || canceled != "run-1" {
		t.Fatalf("status = %d canceled=%q", rec.Code, canceled)
	}
}

func TestRerunUsesRerunDependency(t *testing.T) {
	var gotRunID string
	var gotFailedOnly bool
	router := newTestRouter(knownRun(StatusFailed), HandlerDeps{
		Rerun: func(_ context.Context, _, runID string, failedOnly bool) (string, error) {
			gotRunID, gotFailedOnly = runID, failedOnly
			return "run-2", nil
		},
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/runs/run-1/rerun", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	if gotRunID != "run-1" || gotFailedOnly {
		t.Fatalf("rerun args = %q, %v; want run-1, false", gotRunID, gotFailedOnly)
	}
}

func TestRetryStepCreatesRun(t *testing.T) {
	var gotRunID, gotStep string
	router := newTestRouter(knownRun(StatusFailed), HandlerDeps{
		RetryStep: func(_ context.Context, _, runID, step string) (string, error) {
			gotRunID, gotStep = runID, step
			return "run-2", nil
		},
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/runs/run-1/steps/train/retry", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if gotRunID != "run-1" || gotStep != "train" {
		t.Fatalf("retry args = %q, %q", gotRunID, gotStep)
	}
}

// stubRunHooks is a configurable RunHooks for testing hook dispatch.
type stubRunHooks struct {
	beforeGetRun func(ctx context.Context, r *http.Request, id string) error
}

func (h *stubRunHooks) BeforeListRuns(_ context.Context, _ *http.Request) (RunFilter, error) {
	return RunFilter{}, nil
}
func (h *stubRunHooks) BeforeCreateRun(_ context.Context, _ *http.Request, _ string) error {
	return nil
}
func (h *stubRunHooks) BeforeGetRun(ctx context.Context, r *http.Request, id string) error {
	if h.beforeGetRun != nil {
		return h.beforeGetRun(ctx, r, id)
	}
	return nil
}
func (h *stubRunHooks) BeforeGetLogs(_ context.Context, _ *http.Request, _, _ string) error {
	return nil
}

func TestBeforeGetRunHookRejectsTheRequest(t *testing.T) {
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{Hooks: &stubRunHooks{beforeGetRun: func(context.Context, *http.Request, string) error {
		return fmt.Errorf("not yours")
	}}})
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/runs/run-1", nil),
		httptest.NewRequest(http.MethodPost, "/runs/run-1/cancel", nil),
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403", req.Method, req.URL.Path, rec.Code)
		}
	}
}
