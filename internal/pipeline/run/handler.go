package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/statsapi"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/workloadlog"
	"slices"
)

// ErrNotFound reports a run that does not exist in the project.
var ErrNotFound = errors.New("run not found")

// ErrNotFailed refuses a retry of a run that is not failed. The run
// lifecycle wraps it with the run's status.
var ErrNotFailed = errors.New("only a failed run can be retried")

// ErrDeleted refuses what needs the files of a run that is deleted or about to
// be (Run.Deletion).
var ErrDeleted = errors.New("the files of the run are deleted")

// RunHooks provides pre-request authorization hooks.
type RunHooks interface {
	BeforeListRuns(ctx context.Context, r *http.Request) (RunFilter, error)
	BeforeCreateRun(ctx context.Context, r *http.Request, yaml string) error
	BeforeGetRun(ctx context.Context, r *http.Request, id string) error
	BeforeGetLogs(ctx context.Context, r *http.Request, runID, step string) error
}

// StepLogFunc says how the log of the step's attempt s.Attempts is read: from the
// stored file if there is one, else from the runtime.
type StepLogFunc func(ctx context.Context, s *Step) (read workloadlog.Read, stored bool, err error)

// ArtifactProvider lists and serves a run's artifacts from the project's
// store.
type ArtifactProvider interface {
	List(ctx context.Context, projectID, runID string) ([]StepArtifacts, error)
	// Open reads one file, named as in ServeDownload, and says its size.
	// ErrNotFound without one.
	Open(ctx context.Context, projectID, runID, step, rest string) (io.ReadCloser, int64, error)
	ServeDownload(w http.ResponseWriter, r *http.Request, projectID, runID, step, rest string)
}

// SubmitRequest is the body of POST /runs.
type SubmitRequest struct {
	YAML       string         `json:"yaml"`
	Params     map[string]any `json:"params,omitempty"`
	Experiment string         `json:"experiment,omitempty"`
	Name       string         `json:"name,omitempty"`
}

// PatchRequest is the body of PATCH /runs/{id}; what is absent stays. An empty
// name removes it.
type PatchRequest struct {
	Name *string `json:"name"`
	Keep *bool   `json:"keep"`
}

// HandlerDeps holds the run handler's collaborators. The handler is
// mounted on the Member project router (the execution plane that owns the
// project), which pins the project context from the Home's signed
// delegation; it reads the Member's own repositories and statistics and
// starts work through the run lifecycle.
type HandlerDeps struct {
	Runs  Repository
	Steps StepRepository
	// Submit starts one run in ctx's project.
	Submit    func(ctx context.Context, req SubmitRequest) (string, error)
	Cancel    func(ctx context.Context, projectID, runID string) error
	Rerun     func(ctx context.Context, projectID, runID string) (string, error)
	Retry     func(ctx context.Context, projectID, runID string) error
	Stats     *statsstore.Store
	StepLog   StepLogFunc
	Artifacts ArtifactProvider
	// Retention tells when the run is deleted.
	Retention func(ctx context.Context, r *Run) (Retention, error)
	Hooks     RunHooks
}

// Handler is the Gin HTTP handler for the /runs domain.
type Handler struct {
	deps HandlerDeps
}

// NewHandler creates a new run Handler with the given dependencies.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{deps: deps}
}

func projectID(c *gin.Context) string {
	ctx, _ := project.FromContext(c.Request.Context())
	return ctx.ID
}

// getRun loads a run of the request's project; nil with ErrNotFound when
// it does not exist there.
func (h *Handler) getRun(ctx context.Context, projectID, runID string) (*Run, error) {
	r, err := h.deps.Runs.Get(ctx, projectID, runID)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrNotFound
	}
	return r, nil
}

// WriteError answers an error of a run route, and of the routes of other
// domains that start runs: what the caller did wrong keeps its status and
// text, anything else is a 500 with the cause only in the log.
func WriteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "run not found")
	case errors.Is(err, ErrNotFailed), errors.Is(err, ErrDeleted):
		httpx.Error(c, http.StatusConflict, err.Error())
	case errors.Is(err, pipeline.ErrInvalidRunInput):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}

func (h *Handler) hookGetRun(c *gin.Context, runID string) bool {
	if h.deps.Hooks == nil {
		return true
	}
	if err := h.deps.Hooks.BeforeGetRun(c.Request.Context(), c.Request, runID); err != nil {
		httpx.Error(c, http.StatusForbidden, err.Error())
		return false
	}
	return true
}

func (h *Handler) hookGetLogs(c *gin.Context, runID, step string) bool {
	if h.deps.Hooks == nil {
		return true
	}
	if err := h.deps.Hooks.BeforeGetLogs(c.Request.Context(), c.Request, runID, step); err != nil {
		httpx.Error(c, http.StatusForbidden, err.Error())
		return false
	}
	return true
}

func (h *Handler) hookCreateRun(c *gin.Context, yaml string) bool {
	if h.deps.Hooks == nil {
		return true
	}
	if err := h.deps.Hooks.BeforeCreateRun(c.Request.Context(), c.Request, yaml); err != nil {
		httpx.Error(c, http.StatusForbidden, err.Error())
		return false
	}
	return true
}

// RegisterRoutes mounts all /runs routes onto the given router group.
// Read routes are accessible to viewers; write routes require member role.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	// Viewer routes
	routes.Viewer.GET("/runs", h.listRuns)
	routes.Viewer.GET("/runs/pipelines", h.listPipelines)
	routes.Viewer.GET("/runs/metrics/latest", h.listLatestMetrics)
	routes.Viewer.GET("/experiments", h.listExperiments)
	routes.Viewer.GET("/runs/:id", h.getRunDetail)
	routes.Viewer.GET("/runs/:id/steps", h.listSteps)
	routes.Viewer.GET("/runs/:id/steps/:step/logs", h.getLogs)
	routes.Viewer.GET("/runs/:id/steps/:step/logs/stream", h.streamLogs)
	routes.Viewer.GET("/runs/:id/metrics", h.getMetrics)
	routes.Viewer.GET("/runs/:id/metrics/latest", h.getLatestMetrics)
	routes.Viewer.GET("/runs/:id/artifacts", h.listArtifacts)
	routes.Viewer.GET("/runs/:id/artifacts/*path", h.downloadArtifact)
	routes.Viewer.GET("/runs/:id/tables/*path", h.getTable)

	// Member routes
	routes.Member.POST("/runs", h.createRun)
	routes.Member.PATCH("/runs/:id", h.patchRun)
	routes.Member.POST("/runs/:id/cancel", h.cancelRun)
	routes.Member.POST("/runs/:id/rerun", h.rerunRun)
	routes.Member.POST("/runs/:id/retry", h.retryRun)
}

// GET /experiments returns repository-aggregated, bounded experiment rows.
func (h *Handler) listExperiments(c *gin.Context) {
	runFilter, ok := h.resolveFilter(c)
	if !ok {
		return
	}
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.deps.Runs.ListExperiments(c.Request.Context(), projectID(c), ExperimentFilter{PipelineName: runFilter.PipelineName, Query: q})
	httpx.WriteList(c, page, err, NewExperimentSummaryResponses)
}

// GET /runs/pipelines answers the pipelines that have a run, with status one
// of that status: what a form can choose a run of.
func (h *Handler) listPipelines(c *gin.Context) {
	filter, ok := h.resolveFilter(c)
	if !ok {
		return
	}
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.deps.Runs.ListPipelines(c.Request.Context(), projectID(c), c.Query("status"), q)
	if name := filter.PipelineName; name != "" { // the caller may see this one only
		page = listing.All(slices.DeleteFunc(page.Items, func(p PipelineSummary) bool { return p.Name != name }))
	}
	httpx.WriteList(c, page, err, NewPipelineSummaryResponses)
}

// GET /runs/metrics/latest answers the latest values of the runs GET /runs
// answers for the same query, in one request instead of one for each run.
func (h *Handler) listLatestMetrics(c *gin.Context) {
	filter, ok := h.resolveFilter(c)
	if !ok {
		return
	}
	if filter.Experiment = c.Query("experiment"); filter.Experiment == "" {
		httpx.Error(c, http.StatusBadRequest, "experiment is required")
		return
	}
	if filter.Query, ok = httpx.ListQuery(c); !ok {
		return
	}
	ctx, pid := c.Request.Context(), projectID(c)
	runs, err := h.deps.Runs.List(ctx, pid, filter)
	if err != nil {
		httpx.ListError(c, err)
		return
	}
	points, err := latestMetrics(ctx, h.deps.Stats.Metrics, runs.Items, statsstore.MetricQuery{ProjectID: pid})
	if err != nil {
		statsapi.WriteError(c, err)
		return
	}
	c.Header("X-Total-Count", strconv.Itoa(runs.Total))
	c.JSON(http.StatusOK, NewMetricPointResponses(slices.Concat(points...)))
}

// GET /runs
func (h *Handler) listRuns(c *gin.Context) {
	filter, ok := h.resolveFilter(c)
	if !ok {
		return
	}
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	filter.Status = c.Query("status")
	filter.Experiment = c.Query("experiment")
	filter.ScheduleID = c.Query("schedule_id")
	if pipelineName := c.Query("pipeline_name"); pipelineName != "" {
		if filter.PipelineName != "" && filter.PipelineName != pipelineName {
			httpx.WriteList(c, listing.Page[*Run]{}, nil, NewRunResponses)
			return
		}
		filter.PipelineName = pipelineName
	}
	ctx, pid := c.Request.Context(), projectID(c)
	step, key := c.Query("metric_step"), c.Query("metric_key")
	filter.Query = q
	if step == "" || key == "" {
		page, err := h.deps.Runs.List(ctx, pid, filter)
		httpx.WriteList(c, page, err, NewRunResponses)
		return
	}
	// The selected metric backend can be external. Rank all matching runs
	// before slicing, leaving ordinary pagination with the run repository.
	filter.Query = listing.Query{Search: q.Search}
	runs, err := h.deps.Runs.List(ctx, pid, filter)
	if err != nil {
		httpx.ListError(c, err)
		return
	}
	query := statsstore.MetricQuery{ProjectID: pid, StepName: step, Keys: []string{key}}
	if err := sortByLatestMetric(ctx, h.deps.Stats.Metrics, runs.Items, query, c.Query("metric_order") == "asc"); err != nil {
		statsapi.WriteError(c, err)
		return
	}
	page, err := listing.Slice(runs.Items, listing.Query{Limit: q.Limit, Offset: q.Offset}, nil, nil)
	httpx.WriteList(c, page, err, NewRunResponses)
}

// POST /runs
func (h *Handler) createRun(c *gin.Context) {
	var body SubmitRequest
	if !httpx.BindJSON(c, &body) {
		return
	}
	if body.YAML == "" {
		httpx.Error(c, http.StatusBadRequest, "yaml is required")
		return
	}
	if !h.hookCreateRun(c, body.YAML) {
		return
	}
	runID, err := h.deps.Submit(c.Request.Context(), body)
	if err != nil {
		WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, RunCreatedResponse{RunID: runID})
}

// GET /runs/:id
func (h *Handler) getRunDetail(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	r, err := h.getRun(ctx, pid, runID)
	if err != nil {
		WriteError(c, err)
		return
	}
	if !h.hookGetRun(c, runID) {
		return
	}
	steps, err := h.deps.Steps.List(ctx, pid, runID)
	if err != nil {
		slog.Warn("list run steps failed", "run_id", runID, "err", err)
		steps = nil
	}
	retention, err := h.deps.Retention(ctx, r)
	if err != nil {
		WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, RunDetailResponse{Run: NewRunResponse(r), Steps: NewStepResponses(steps), Retention: retention})
}

// PATCH /runs/:id
func (h *Handler) patchRun(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	r, err := h.getRun(ctx, pid, runID)
	if err != nil {
		WriteError(c, err)
		return
	}
	if !h.hookGetRun(c, runID) {
		return
	}
	var body PatchRequest
	if !httpx.BindJSON(c, &body) {
		return
	}
	if body.Name == nil && body.Keep == nil {
		httpx.Error(c, http.StatusBadRequest, "name or keep is required")
		return
	}
	changed := *r
	if body.Name != nil {
		changed.Name = strings.TrimSpace(*body.Name)
		if err := CheckName(changed.Name); err != nil {
			WriteError(c, err)
			return
		}
	}
	if body.Keep != nil {
		changed.Keep = *body.Keep
		if err := h.deps.Runs.SetKeep(ctx, pid, runID, changed.Keep); err != nil {
			WriteError(c, err)
			return
		}
	}
	if body.Name != nil {
		if err := h.deps.Runs.Rename(ctx, pid, runID, changed.Name); err != nil {
			WriteError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, NewRunResponse(&changed))
}

// POST /runs/:id/cancel
func (h *Handler) cancelRun(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	r, err := h.getRun(ctx, pid, runID)
	if err != nil {
		WriteError(c, err)
		return
	}
	if !h.hookGetRun(c, runID) {
		return
	}
	switch r.Status {
	case StatusCanceled, StatusSuccess, StatusFailed:
		c.JSON(http.StatusOK, RunStatusResponse{Status: r.Status})
		return
	}
	if err := h.deps.Cancel(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, RunStatusResponse{Status: StatusCanceled})
}

// POST /runs/:id/rerun
func (h *Handler) rerunRun(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	if !h.hookGetRun(c, runID) {
		return
	}
	newRunID, err := h.deps.Rerun(ctx, pid, runID)
	if err != nil {
		WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, RunCreatedResponse{RunID: newRunID})
}

// POST /runs/:id/retry
func (h *Handler) retryRun(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	if !h.hookGetRun(c, runID) {
		return
	}
	if err := h.deps.Retry(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, RunStatusResponse{Status: StatusRunning})
}

// GET /runs/:id/steps
func (h *Handler) listSteps(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	steps, err := h.deps.Steps.List(ctx, pid, runID)
	if err != nil {
		WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewStepResponses(steps))
}

// checkStepLog lets the request read a step's log and returns the attempt it
// asks for, 0 for the current one. A run of another project, or none, answers
// 404, like the run's other sub-resources. It returns false when the response is
// already written.
func (h *Handler) checkStepLog(c *gin.Context) (attempt int, ok bool) {
	runID := c.Param("id")
	if !h.hookGetLogs(c, runID, c.Param("step")) {
		return 0, false
	}
	if raw := c.Query("attempt"); raw != "" {
		var err error
		if attempt, err = strconv.Atoi(raw); err != nil || attempt <= 0 {
			httpx.Error(c, http.StatusBadRequest, "attempt must be a positive integer")
			return 0, false
		}
	}
	if _, err := h.getRun(c.Request.Context(), projectID(c), runID); err != nil {
		WriteError(c, err)
		return 0, false
	}
	return attempt, true
}

func (h *Handler) stepLog(ctx context.Context, projectID, runID, stepName string, attempt int) (statsapi.WorkloadState, error) {
	r, err := h.getRun(ctx, projectID, runID)
	if err != nil {
		return statsapi.WorkloadState{}, err
	}
	steps, err := h.deps.Steps.List(ctx, projectID, runID)
	if err != nil {
		return statsapi.WorkloadState{}, err
	}
	return AttemptLog(ctx, r, steps, stepName, attempt, h.deps.StepLog)
}

// AttemptLog is the log of one attempt of r's step, 0 for its current one: the
// stored file if there is one, else the runtime's. An attempt that has not
// started has no log.
func AttemptLog(ctx context.Context, r *Run, steps []*Step, stepName string, attempt int, open StepLogFunc) (statsapi.WorkloadState, error) {
	var err error
	log := statsapi.WorkloadState{Status: r.Status, Ended: r.Status != StatusRunning}
	for _, row := range steps {
		if row.StepName != stepName {
			continue
		}
		s := *row
		if 0 < attempt && attempt < s.Attempts {
			// Only a failed attempt is followed by another.
			s.Attempts, s.Status = attempt, StepFailed
		}
		log.Status, log.Ended = s.Status, log.Ended || s.Status != StepPending && s.Status != StepRunning
		if s.Attempts == 0 || attempt > s.Attempts {
			break
		}
		if log.Read, log.Stored, err = open(ctx, &s); err != nil {
			return statsapi.WorkloadState{}, err
		}
		log.Ended = log.Ended || log.Stored
	}
	return log, nil
}

// GET /runs/:id/steps/:step/logs?attempt=
func (h *Handler) getLogs(c *gin.Context) {
	attempt, ok := h.checkStepLog(c)
	if !ok {
		return
	}
	statsapi.ServeWorkloadLog(c, func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
		log, err := h.stepLog(ctx, projectID(c), c.Param("id"), c.Param("step"), attempt)
		if err != nil || log.Read == nil {
			return err
		}
		return log.Read(ctx, cursor, follow, emit)
	})
}

// GET /runs/:id/steps/:step/logs/stream?attempt=  — SSE, ends with the attempt
func (h *Handler) streamLogs(c *gin.Context) {
	attempt, ok := h.checkStepLog(c)
	if !ok {
		return
	}
	statsapi.StreamWorkloadLog(c, func(ctx context.Context) statsapi.WorkloadState {
		log, err := h.stepLog(ctx, projectID(c), c.Param("id"), c.Param("step"), attempt)
		if err != nil {
			log.Read = func(context.Context, string, bool, func(workloadlog.Line) error) error { return err }
		}
		return log
	})
}

// GET /runs/:id/metrics/latest
func (h *Handler) getLatestMetrics(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	points, err := statsstore.LatestMetrics(ctx, h.deps.Stats.Metrics, statsstore.MetricQuery{ProjectID: pid, RunID: runID})
	if err != nil {
		statsapi.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewMetricPointResponses(points))
}

// GET /runs/:id/metrics
func (h *Handler) getMetrics(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	query := statsstore.MetricQuery{ProjectID: pid, RunID: runID, StepName: c.Query("step"), Keys: c.QueryArray("key"), Cursor: c.Query("cursor")}
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			httpx.Error(c, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		query.Limit = limit
	}
	for name, target := range map[string]*time.Time{"since": &query.Since, "until": &query.Until} {
		if value := c.Query(name); value != "" {
			parsed, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("%s must be an RFC3339 timestamp", name))
				return
			}
			*target = parsed
		}
	}
	if !query.Since.IsZero() && !query.Until.IsZero() && query.Since.After(query.Until) {
		httpx.Error(c, http.StatusBadRequest, "since must not be after until")
		return
	}
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	if h.deps.Stats.Metrics == nil {
		c.JSON(http.StatusOK, []MetricPointResponse{})
		return
	}
	page, err := h.deps.Stats.Metrics.QueryMetrics(ctx, query)
	if err != nil {
		statsapi.WriteError(c, err)
		return
	}
	if page.NextCursor != "" {
		c.Header("X-Next-Cursor", page.NextCursor)
	}
	c.JSON(http.StatusOK, NewMetricPointResponses(page.Points))
}

// GET /runs/:id/artifacts
func (h *Handler) listArtifacts(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	result, err := h.deps.Artifacts.List(ctx, pid, runID)
	if err != nil {
		WriteError(c, err)
		return
	}
	if result == nil {
		result = []StepArtifacts{}
	}
	c.JSON(http.StatusOK, result)
}

// GET /runs/:id/artifacts/*path — streams one file; Range requests are
// served by the store.
func (h *Handler) downloadArtifact(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	// *path starts with "/": the first segment is the step, the rest the
	// artifact file.
	step, rest, _ := strings.Cut(strings.TrimPrefix(c.Param("path"), "/"), "/")
	h.deps.Artifacts.ServeDownload(c.Writer, c.Request, pid, runID, step, rest)
}

// GET /runs/:id/tables/*path — a CSV or TSV file as typed columns and rows.
func (h *Handler) getTable(c *gin.Context) {
	ctx, pid, runID := c.Request.Context(), projectID(c), c.Param("id")
	if _, err := h.getRun(ctx, pid, runID); err != nil {
		WriteError(c, err)
		return
	}
	table, err := ReadTable(ctx, h.deps.Artifacts, pid, runID, strings.TrimPrefix(c.Param("path"), "/"))
	switch {
	case errors.Is(err, ErrNoFile):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrTableTooLarge):
		httpx.Error(c, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, ErrNotTable):
		httpx.Error(c, http.StatusUnprocessableEntity, err.Error())
	case err != nil:
		httpx.InternalError(c, err)
	default:
		c.JSON(http.StatusOK, table)
	}
}

// resolveFilter returns the effective RunFilter for a list request,
// applying the BeforeListRuns hook when present. It returns false if the
// hook rejected the request (response already written). Only the hook's
// PipelineName is applied.
func (h *Handler) resolveFilter(c *gin.Context) (RunFilter, bool) {
	if h.deps.Hooks == nil {
		return RunFilter{}, true
	}
	f, err := h.deps.Hooks.BeforeListRuns(c.Request.Context(), c.Request)
	if err != nil {
		httpx.Error(c, http.StatusForbidden, err.Error())
		return RunFilter{}, false
	}
	return RunFilter{PipelineName: f.PipelineName}, true
}
