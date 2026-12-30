package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
)

// HandlerDeps holds all dependencies required by the schedule handler.
type HandlerDeps struct {
	Schedules Repository
	Runs      run.Repository
	Parse     func(yaml []byte) (*pipeline.Pipeline, error)
	// Sched keeps the in-memory Scheduler in sync with DB changes.
	// If nil, schedule mutations are persisted to DB only (useful in tests).
	Sched    SchedulerAPI
	NextTime NextTimeFunc
	Backfill func(ctx context.Context, projectID, id string, from, to time.Time) ([]string, error)
	// GenID generates a unique schedule ID prefix (e.g. "sch-run-xxx").
	GenID func() string
}

// sched returns a no-op SchedulerAPI when none is configured.
func (h *Handler) sched() SchedulerAPI {
	if h.deps.Sched != nil {
		return h.deps.Sched
	}
	return noopScheduler{}
}

type noopScheduler struct{}

func (noopScheduler) Add(*Schedule) error { return nil }
func (noopScheduler) Remove(string)       {}

// Handler is the Gin HTTP handler for the /schedules domain.
type Handler struct {
	deps HandlerDeps
}

// NewHandler creates a new schedule Handler with the given dependencies.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{deps: deps}
}

func currentProjectID(c *gin.Context) string {
	projectContext, _ := project.FromContext(c.Request.Context())
	return projectContext.ID
}

// RegisterRoutes mounts all /schedules routes onto the given router group.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/schedules", h.listSchedules)
	routes.Viewer.GET("/schedules/next-runs", h.previewNextRuns)
	routes.Viewer.GET("/schedules/:id", h.getSchedule)
	routes.Viewer.GET("/schedules/:id/runs", h.listScheduleRuns)

	routes.Member.POST("/schedules", h.createSchedule)
	routes.Member.PATCH("/schedules/:id", h.patchSchedule)
	routes.Member.DELETE("/schedules/:id", h.deleteSchedule)
	routes.Member.POST("/schedules/:id/backfill", h.backfillSchedule)
}

// GET /schedules
func (h *Handler) listSchedules(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	projectID := currentProjectID(c)
	schedules, err := h.deps.Schedules.List(c.Request.Context(), projectID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.deps.Schedules.Count(c.Request.Context(), projectID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, NewScheduleResponses(schedules))
}

// POST /schedules
func (h *Handler) createSchedule(c *gin.Context) {
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}

	if req.Type == "" {
		req.Type = TypeImmediate
	}
	if req.Type != TypeImmediate && req.Type != TypeOnce && req.Type != TypeCron {
		httpx.Error(c, http.StatusBadRequest, "type must be immediate, once, or cron")
		return
	}
	if req.MaxRuns < 0 {
		httpx.Error(c, http.StatusBadRequest, "max_runs must be greater than or equal to 0")
		return
	}

	pl, err := h.deps.Parse([]byte(req.YAML))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	// A raw schedule has no template snapshot for source: local to read;
	// deploy a template version instead.
	if pipeline.UsesSnapshot(pl) {
		httpx.Error(c, http.StatusBadRequest, pipeline.ErrLocalSourceNeedsTemplate.Error())
		return
	}

	if err := pl.ValidateParams(req.Params); err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}

	now := time.Now().UTC()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = pl.Metadata.Name
	}

	paramsJSON := "{}"
	if req.Params != nil {
		if b, err := json.Marshal(req.Params); err == nil {
			paramsJSON = string(b)
		}
	}

	id := "sch-" + time.Now().Format("20060102150405.000000000")
	if h.deps.GenID != nil {
		id = h.deps.GenID()
	}

	sc := &Schedule{
		ID:           id,
		ProjectID:    currentProjectID(c),
		Name:         name,
		PipelineYAML: req.YAML,
		ScheduleType: req.Type,
		ParamsJSON:   paramsJSON,
		Enabled:      true,
		MaxRuns:      req.MaxRuns,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	switch req.Type {
	case TypeCron:
		if err := ApplyCron(sc, req.Cron, now, h.deps.NextTime); err != nil {
			WriteCronError(c, err)
			return
		}

	case TypeOnce:
		if req.RunAt == nil || req.RunAt.IsZero() {
			httpx.Error(c, http.StatusBadRequest, "run_at is required for type=once")
			return
		}
		sc.NextRunAt = req.RunAt.UTC()

	case TypeImmediate:
		sc.NextRunAt = now
	}

	if err := h.deps.Schedules.Create(c.Request.Context(), sc); err != nil {
		httpx.InternalError(c, err)
		return
	}

	if err := h.sched().Add(sc); err != nil {
		// Non-fatal: schedule is persisted; warn but don't fail the request.
		_ = err
	}

	c.JSON(http.StatusCreated, CreatedResponse{ScheduleID: sc.ID})
}

// WriteCronError answers an error of NextRuns or ApplyCron: 400 for an
// expression they refuse.
func WriteCronError(c *gin.Context, err error) {
	if errors.Is(err, ErrNextTimeMissing) {
		httpx.InternalError(c, err)
		return
	}
	httpx.Error(c, http.StatusBadRequest, err.Error())
}

// nextRunsPreviewed is how many run times GET /schedules/next-runs returns.
const nextRunsPreviewed = 5

// GET /schedules/next-runs?cron=…
func (h *Handler) previewNextRuns(c *gin.Context) {
	times, err := NextRuns(c.Query("cron"), time.Now(), nextRunsPreviewed, h.deps.NextTime)
	if err != nil {
		WriteCronError(c, err)
		return
	}
	c.JSON(http.StatusOK, NextRunsResponse{NextRuns: times})
}

// GET /schedules/:id
func (h *Handler) getSchedule(c *gin.Context) {
	id := c.Param("id")
	sc, err := h.deps.Schedules.Get(c.Request.Context(), currentProjectID(c), id)
	if httpx.LookupFailed(c, err, sc != nil, "schedule not found") {
		return
	}
	c.JSON(http.StatusOK, NewScheduleResponse(sc))
}

// PATCH /schedules/:id
func (h *Handler) patchSchedule(c *gin.Context) {
	id := c.Param("id")
	var req PatchRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.Enabled == nil && req.MaxRuns == nil {
		httpx.Error(c, http.StatusBadRequest, "enabled or max_runs is required")
		return
	}
	if req.MaxRuns != nil && *req.MaxRuns < 0 {
		httpx.Error(c, http.StatusBadRequest, "max_runs must be >= 0")
		return
	}
	projectID := currentProjectID(c)
	sc, err := h.deps.Schedules.Get(c.Request.Context(), projectID, id)
	if httpx.LookupFailed(c, err, sc != nil, "schedule not found") {
		return
	}
	if req.MaxRuns != nil {
		if err := h.deps.Schedules.SetMaxRuns(c.Request.Context(), projectID, id, *req.MaxRuns); err != nil {
			httpx.InternalError(c, err)
			return
		}
		sc.MaxRuns = *req.MaxRuns
	}
	if req.Enabled != nil {
		if err := h.deps.Schedules.SetEnabled(c.Request.Context(), projectID, id, *req.Enabled); err != nil {
			httpx.InternalError(c, err)
			return
		}
		sc.Enabled = *req.Enabled
		if *req.Enabled {
			_ = h.sched().Add(sc)
		} else {
			h.sched().Remove(id)
		}
	}
	c.JSON(http.StatusOK, NewScheduleResponse(sc))
}

// DELETE /schedules/:id
func (h *Handler) deleteSchedule(c *gin.Context) {
	id := c.Param("id")
	if sc, err := h.deps.Schedules.Get(c.Request.Context(), currentProjectID(c), id); httpx.LookupFailed(c, err, sc != nil, "schedule not found") {
		return
	}
	if err := h.deps.Schedules.Delete(c.Request.Context(), currentProjectID(c), id); err != nil {
		httpx.InternalError(c, err)
		return
	}
	h.sched().Remove(id)
	c.Status(http.StatusNoContent)
}

// POST /schedules/:id/backfill
func (h *Handler) backfillSchedule(c *gin.Context) {
	id := c.Param("id")
	if sc, err := h.deps.Schedules.Get(c.Request.Context(), currentProjectID(c), id); httpx.LookupFailed(c, err, sc != nil, "schedule not found") {
		return
	}
	var req BackfillRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.From.IsZero() || req.To.IsZero() || req.To.Before(req.From) {
		httpx.Error(c, http.StatusBadRequest, "from and to must define a valid range")
		return
	}
	if h.deps.Backfill == nil {
		httpx.Error(c, http.StatusInternalServerError, "Backfill not configured")
		return
	}
	runIDs, err := h.deps.Backfill(c.Request.Context(), currentProjectID(c), id, req.From, req.To)
	if err != nil {
		run.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, BackfillResponse{RunIDs: runIDs})
}

// GET /schedules/:id/runs
func (h *Handler) listScheduleRuns(c *gin.Context) {
	id := c.Param("id")
	if sc, err := h.deps.Schedules.Get(c.Request.Context(), currentProjectID(c), id); httpx.LookupFailed(c, err, sc != nil, "schedule not found") {
		return
	}
	projectContext, _ := project.FromContext(c.Request.Context())
	runs, err := h.deps.Runs.List(c.Request.Context(), projectContext.ID, run.RunFilter{ScheduleID: id})
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, run.NewRunResponses(runs))
}
