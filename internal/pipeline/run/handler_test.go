package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/workloadlog"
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

	run   *Run
	steps []*Step
	runs  []*Run

	renamed []string

	listFilter       RunFilter
	experimentFilter ExperimentFilter
	experiments      []ExperimentSummary
	kept             []bool
	keepErr          error
}

func (f *fakeRuns) Get(_ context.Context, _, id string) (*Run, error) {
	if f.run == nil || f.run.ID != id {
		return nil, nil
	}
	return f.run, nil
}

func (f *fakeRuns) Rename(_ context.Context, _, _, name string) error {
	f.renamed = append(f.renamed, name)
	return nil
}

func (f *fakeRuns) SetKeep(_ context.Context, _, _ string, keep bool) error {
	f.kept = append(f.kept, keep)
	return f.keepErr
}

func (f *fakeRuns) List(_ context.Context, _ string, filter RunFilter) (listing.Page[*Run], error) {
	f.listFilter = filter
	return listing.All(f.runs), nil
}

func (f *fakeRuns) ListPipelines(context.Context, string, string, string, listing.Query) (listing.Page[PipelineSummary], error) {
	return listing.Page[PipelineSummary]{}, nil
}

func (f *fakeRuns) ListExperiments(_ context.Context, _ string, filter ExperimentFilter) (listing.Page[ExperimentSummary], error) {
	f.experimentFilter = filter
	return listing.All(f.experiments), nil
}

// List of steps shadows Repository.List by name, so steps go through
// stepList.
type fakeSteps struct {
	StepRepository
	runs *fakeRuns
}

func (f fakeSteps) List(context.Context, string, string) ([]*Step, error) { return f.runs.steps, nil }

type fakeMetrics struct {
	statsstore.MetricBackend
	query func(statsstore.MetricQuery) (statsstore.MetricPage, error)
}

func (f fakeMetrics) QueryMetrics(_ context.Context, q statsstore.MetricQuery) (statsstore.MetricPage, error) {
	return f.query(q)
}

// newTestRouter mounts the handler for project test-proj over runs with
// default lifecycle functions; deps overrides them.
func newTestRouter(runs *fakeRuns, deps HandlerDeps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	deps.Runs = runs
	deps.Steps = fakeSteps{runs: runs}
	if deps.Stats == nil {
		deps.Stats = statsstore.NewStore(nil, statsstore.Capabilities{}, nil)
	}
	if deps.Submit == nil {
		deps.Submit = func(context.Context, SubmitRequest) (string, error) { return "run-1", nil }
	}
	if deps.Retention == nil {
		deps.Retention = func(context.Context, *Run) (Retention, error) { return Retention{}, nil }
	}
	if deps.Cancel == nil {
		deps.Cancel = func(context.Context, string, string) error { return nil }
	}
	if deps.Rerun == nil {
		deps.Rerun = func(context.Context, string, string) (string, error) { return "run-2", nil }
	}
	if deps.Retry == nil {
		deps.Retry = func(context.Context, string, string) error { return nil }
	}
	router := gin.New()
	NewHandler(deps).RegisterRoutes(project.NewRoleRoutes(router.Group("", injectProjectContext("test-proj"))))
	return router
}

func knownRun(status string) *fakeRuns {
	return &fakeRuns{run: &Run{ID: "run-1", ProjectID: "test-proj", Status: status}}
}

// A step's log is the one of its current attempt. Its stream ends when the
// attempt has: with the stored log, or with the step. A step without a stored log
// that ended before this process started is read from the runtime, not followed.
func TestStepLogRoutesReadTheCurrentAttemptsLog(t *testing.T) {
	for name, tc := range map[string]struct {
		step   Step
		stored bool
		text   string
		done   string // the status in the stream's end
	}{
		"stored":            {Step{Status: StepDone, Attempts: 2}, true, "attempt 2 follow false\n", StepDone},
		"stored, no result": {Step{Status: StepRunning, Attempts: 1}, true, "attempt 1 follow false\n", StepRunning},
		"ended, not stored": {Step{Status: StepFailed, Attempts: 1}, false, "attempt 1 follow false\n", StepFailed},
		"never started":     {Step{Status: StepSkipped}, false, "", StepSkipped},
	} {
		runs := knownRun(StatusRunning)
		step := tc.step
		step.StepName = "train"
		runs.steps = []*Step{{StepName: "prep", Status: StepDone, Attempts: 7}, &step}
		router := newTestRouter(runs, HandlerDeps{StepLog: func(_ context.Context, s *Step) (workloadlog.Read, bool, error) {
			return func(_ context.Context, _ string, follow bool, emit func(workloadlog.Line) error) error {
				return emit(workloadlog.Line{Text: fmt.Sprintf("attempt %d follow %t", s.Attempts, follow)})
			}, tc.stored, nil
		}})
		get := func(path string) string {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: GET %s = %d: %s", name, path, rec.Code, rec.Body)
			}
			return rec.Body.String()
		}
		if got := get("/runs/run-1/steps/train/logs"); got != tc.text {
			t.Errorf("%s: log = %q, want %q", name, got, tc.text)
		}
		stream := get("/runs/run-1/steps/train/logs/stream")
		if !strings.Contains(stream, strings.TrimSuffix(tc.text, "\n")) || !strings.HasSuffix(stream, `data: {"status":"`+tc.done+"\"}\n\n") {
			t.Errorf("%s: stream = %q", name, stream)
		}
	}
}

// A request may name an earlier attempt, which has ended even while the current
// one runs. One that has not started has no log.
func TestStepLogOfANamedAttempt(t *testing.T) {
	runs := knownRun(StatusRunning)
	runs.steps = []*Step{{StepName: "train", Status: StepRunning, Attempts: 2}}
	router := newTestRouter(runs, HandlerDeps{StepLog: func(_ context.Context, s *Step) (workloadlog.Read, bool, error) {
		return func(_ context.Context, _ string, _ bool, emit func(workloadlog.Line) error) error {
			return emit(workloadlog.Line{Text: fmt.Sprintf("attempt %d", s.Attempts)})
		}, false, nil
	}})
	for query, want := range map[string]struct {
		code int
		text string
	}{
		"":           {http.StatusOK, "attempt 2\n"},
		"?attempt=1": {http.StatusOK, "attempt 1\n"},
		"?attempt=2": {http.StatusOK, "attempt 2\n"},
		"?attempt=3": {http.StatusOK, ""},
		"?attempt=0": {http.StatusBadRequest, ""},
		"?attempt=x": {http.StatusBadRequest, ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs"+query, nil))
		if rec.Code != want.code || want.code == http.StatusOK && rec.Body.String() != want.text {
			t.Errorf("GET logs%s = %d %q, want %d %q", query, rec.Code, rec.Body, want.code, want.text)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs/stream?attempt=1", nil))
	if body := rec.Body.String(); !strings.Contains(body, "attempt 1") || !strings.HasSuffix(body, "data: {\"status\":\"failed\"}\n\n") {
		t.Errorf("stream = %q", body)
	}
}

func TestStepLogOfAnUnreadableStoreIsUnavailable(t *testing.T) {
	runs := knownRun(StatusSuccess)
	runs.steps = []*Step{{StepName: "train", Status: StepDone, Attempts: 1}}
	router := newTestRouter(runs, HandlerDeps{StepLog: func(context.Context, *Step) (workloadlog.Read, bool, error) {
		return nil, false, errors.New("store is down")
	}})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET logs = %d, want 503", rec.Code)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1/steps/train/logs/stream", nil))
	if body := rec.Body.String(); !strings.Contains(body, "event: stats_error") || strings.Contains(body, "event: done") {
		t.Errorf("stream = %q", body)
	}
}

// A run's sub-resources answer 404 for a run that is not in the project,
// like the run itself.
func TestRunSubResourcesOfAnUnknownRunAreNotFound(t *testing.T) {
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{})
	for _, path := range []string{
		"/runs/other", "/runs/other/steps", "/runs/other/steps/train/logs", "/runs/other/steps/train/logs/stream",
		"/runs/other/metrics", "/runs/other/metrics/latest", "/runs/other/artifacts", "/runs/other/artifacts/train/model/w.bin",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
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
	router := newTestRouter(knownRun(StatusRunning), HandlerDeps{Stats: statsstore.NewStore(metrics, statsstore.Capabilities{}, nil)})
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
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/experiments?search=sweep&limit=10&offset=20", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("status=%d total=%q body=%s", rec.Code, rec.Header().Get("X-Total-Count"), rec.Body.String())
	}
	if got := runs.experimentFilter; got.Search != "sweep" || got.Limit != 10 || got.Offset != 20 {
		t.Fatalf("filter = %+v", got)
	}
}

func TestLatestMetricsAndRunOrderUseTheSameRecord(t *testing.T) {
	// The peak for a is higher than any other run, but its last value
	// (on the second page) is zero. A run with no value must still sort last.
	runs := &fakeRuns{run: &Run{ID: "a"}, runs: []*Run{{ID: "missing"}, {ID: "b"}, {ID: "a"}, {ID: "c"}}}
	metrics := fakeMetrics{query: func(q statsstore.MetricQuery) (statsstore.MetricPage, error) {
		if q.ProjectID != "test-proj" {
			t.Fatalf("project scope = %q", q.ProjectID)
		}
		if q.StepName == "" {
			if q.RunID != "a" || len(q.Keys) != 0 {
				t.Fatalf("summary query = %+v", q)
			}
		} else if q.StepName != "train" || !slices.Equal(q.Keys, []string{"accuracy"}) {
			t.Fatalf("sort query = %+v", q)
		}
		p := statsstore.MetricPoint{ProjectID: q.ProjectID, RunID: q.RunID, StepName: "train", Key: "accuracy", ID: 1, Value: 75}
		switch q.RunID {
		case "missing":
			return statsstore.MetricPage{}, nil
		case "a":
			if q.Cursor == "" {
				p.Value = 99
				return statsstore.MetricPage{Points: []statsstore.MetricPoint{p}, NextCursor: statsstore.CursorForMetricQuery(p.ID, q)}, nil
			}
			p.ID, p.Value = 2, 0
		}
		return statsstore.MetricPage{Points: []statsstore.MetricPoint{p}}, nil
	}}
	router := newTestRouter(runs, HandlerDeps{Stats: statsstore.NewStore(metrics, statsstore.Capabilities{}, nil)})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/a/metrics/latest", nil))
	var points []MetricPointResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &points) != nil || len(points) != 1 || points[0].ID != 2 || points[0].Value != 0 || rec.Header().Get("X-Next-Cursor") != "" {
		t.Fatalf("latest = %d %s", rec.Code, rec.Body)
	}
	for _, tc := range []struct {
		query, total string
		ids          []string
	}{
		{"", "4", []string{"c", "b", "a", "missing"}},
		{"&metric_order=asc", "4", []string{"a", "b", "c", "missing"}},
		{"&metric_order=desc&limit=2&offset=1", "4", []string{"b", "a"}},
		{"&metric_order=asc&limit=2&offset=3", "4", []string{"missing"}},
		{"&limit=2&offset=6", "4", []string{}},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs?experiment=sweep-1&metric_step=train&metric_key=accuracy"+tc.query, nil))
		if got := runs.listFilter; got != (RunFilter{Experiment: "sweep-1"}) {
			t.Fatalf("filter = %+v", got)
		}
		var rows []RunResponse
		if rec.Code != http.StatusOK || rec.Header().Get("X-Total-Count") != tc.total || json.Unmarshal(rec.Body.Bytes(), &rows) != nil || rows == nil {
			t.Fatalf("%s: status=%d total=%q body=%s", tc.query, rec.Code, rec.Header().Get("X-Total-Count"), rec.Body)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.ID)
		}
		if !slices.Equal(got, tc.ids) {
			t.Errorf("%s: got %v want %v", tc.query, got, tc.ids)
		}
	}
}

func TestLatestMetricsAndRunOrderRejectPartialResults(t *testing.T) {
	runs := knownRun(StatusSuccess)
	runs.runs = []*Run{runs.run}
	metrics := fakeMetrics{query: func(q statsstore.MetricQuery) (statsstore.MetricPage, error) {
		if q.Cursor != "" {
			return statsstore.MetricPage{}, statsstore.ErrBackendUnavailable
		}
		return statsstore.MetricPage{Points: []statsstore.MetricPoint{{ID: 1, StepName: "train", Key: "accuracy", Value: 42}}, NextCursor: statsstore.CursorForMetricQuery(1, q)}, nil
	}}
	router := newTestRouter(runs, HandlerDeps{Stats: statsstore.NewStore(metrics, statsstore.Capabilities{}, nil)})
	for _, path := range []string{"/runs/run-1/metrics/latest", "/runs?metric_step=train&metric_key=accuracy&limit=1"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "stats_backend_unavailable") {
			t.Errorf("%s: status=%d body=%s", path, rec.Code, rec.Body)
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

func TestListRunsScheduleFilter(t *testing.T) {
	runs := &fakeRuns{
		runs: []*Run{{ID: "run-1", ProjectID: "test-proj", ScheduleID: "sch-1", PipelineName: "train", PipelineVersion: 3, Status: StatusSuccess}},
	}
	router := newTestRouter(runs, HandlerDeps{})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs?schedule_id=sch-1&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if runs.listFilter.ScheduleID != "sch-1" || rec.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("filter = %+v total=%q", runs.listFilter, rec.Header().Get("X-Total-Count"))
	}
	body := rec.Body.String()
	if strings.Contains(body, `"steps"`) || !strings.Contains(body, `"id":"run-1"`) || !strings.Contains(body, `"pipeline_version":3`) {
		t.Fatalf("response = %s", body)
	}
}

// GET /runs/{id} returns the pipeline YAML as stored (ADR 0012) and always
// lists the steps.
func TestGetRunReturnsStoredYAMLAndAlwaysListsSteps(t *testing.T) {
	runs := &fakeRuns{run: &Run{ID: "run-1", ProjectID: "test-proj", Status: StatusRunning, PipelineYAML: "env:\n  password: hunter2\n"}}
	router := newTestRouter(runs, HandlerDeps{})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"pipeline_yaml":"env:\n  password: hunter2\n"`) || !strings.Contains(rec.Body.String(), `"steps":[]`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCreateRunPassesTheRequest(t *testing.T) {
	var got SubmitRequest
	router := newTestRouter(&fakeRuns{}, HandlerDeps{
		Submit: func(_ context.Context, req SubmitRequest) (string, error) {
			got = req
			return "run-1", nil
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/runs", strings.NewReader(`{"yaml":"metadata:\n  name: train\n","experiment":"exp-v2"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated || rec.Body.String() != `{"run_id":"run-1"}` {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got.Experiment != "exp-v2" {
		t.Fatalf("request = %+v", got)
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
	router := newTestRouter(knownRun(StatusFailed), HandlerDeps{
		Rerun: func(_ context.Context, _, runID string) (string, error) {
			gotRunID = runID
			return "run-2", nil
		},
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/runs/run-1/rerun", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	if gotRunID != "run-1" {
		t.Fatalf("rerun run = %q, want run-1", gotRunID)
	}
}

// TestRetryAnswersTheRunsStatus: a retry creates no run; a run that is not
// failed is a conflict that names its status.
func TestRetryAnswersTheRunsStatus(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		body   string
	}{
		{nil, http.StatusOK, `{"status":"running"}`},
		{fmt.Errorf("the run is success: %w", ErrNotFailed), http.StatusConflict, `{"error":"the run is success: only a failed run can be retried"}`},
	} {
		var gotRunID string
		router := newTestRouter(knownRun(StatusFailed), HandlerDeps{
			Retry: func(_ context.Context, _, runID string) error {
				gotRunID = runID
				return tc.err
			},
		})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/runs/run-1/retry", nil))
		if rec.Code != tc.status || rec.Body.String() != tc.body || gotRunID != "run-1" {
			t.Errorf("retry of %q = %d %s, want %d %s", gotRunID, rec.Code, rec.Body.String(), tc.status, tc.body)
		}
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
		httptest.NewRequest(http.MethodPost, "/runs/run-1/retry", nil),
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403", req.Method, req.URL.Path, rec.Code)
		}
	}
}

func TestPatchRunKeep(t *testing.T) {
	for _, tc := range []struct {
		body    string
		err     error
		code    int
		kept    []bool
		renamed []string
		says    string
	}{
		{`{"keep":true}`, nil, http.StatusOK, []bool{true}, nil, `"keep":true`},
		{`{"keep":false,"name":"x"}`, nil, http.StatusOK, []bool{false}, []string{"x"}, `"name":"x"`},
		{`{"keep":true,"name":"x"}`, ErrDeleted, http.StatusConflict, []bool{true}, nil, "deleted"},
		{`{"keep":true,"name":"` + strings.Repeat("x", 300) + `"}`, nil, http.StatusBadRequest, nil, nil, "name"},
	} {
		runs := knownRun(StatusSuccess)
		runs.keepErr = tc.err
		req := httptest.NewRequest(http.MethodPatch, "/runs/run-1", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		newTestRouter(runs, HandlerDeps{}).ServeHTTP(rec, req)
		if rec.Code != tc.code || !reflect.DeepEqual(runs.kept, tc.kept) || !reflect.DeepEqual(runs.renamed, tc.renamed) || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("%.40s = %d %s, kept %v, renamed %v", tc.body, rec.Code, rec.Body, runs.kept, runs.renamed)
		}
	}
}

// A name is trimmed, an empty one removes it, and a run that has ended can be
// named too. A body without a name changes nothing.
func TestPatchRunName(t *testing.T) {
	for _, tc := range []struct {
		id, body string
		code     int
		renamed  []string
	}{
		{"run-1", `{"name":" big lr "}`, http.StatusOK, []string{"big lr"}},
		{"run-1", `{"name":""}`, http.StatusOK, []string{""}},
		{"run-1", `{}`, http.StatusBadRequest, nil},
		{"missing", `{"name":"x"}`, http.StatusNotFound, nil},
	} {
		runs := knownRun(StatusSuccess)
		req := httptest.NewRequest(http.MethodPatch, "/runs/"+tc.id, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		newTestRouter(runs, HandlerDeps{}).ServeHTTP(rec, req)
		if rec.Code != tc.code || !reflect.DeepEqual(runs.renamed, tc.renamed) {
			t.Errorf("%s %s = %d %s, renamed %q; want %d, %q", tc.id, tc.body, rec.Code, rec.Body, runs.renamed, tc.code, tc.renamed)
		}
		if tc.code == http.StatusOK && tc.renamed[0] != "" && !strings.Contains(rec.Body.String(), `"name":"big lr"`) {
			t.Errorf("response = %s, want the new name", rec.Body)
		}
	}
}
