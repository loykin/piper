package template

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/storage"
)

// HandlerDeps holds all external dependencies for the pipeline template handler.
type HandlerDeps struct {
	Templates Repository
	// Service saves a new version.
	Service   *Service
	Schedules schedule.Repository
	Store     storage.Store
	// Sched keeps the in-memory Scheduler in sync when a deploy creates a schedule.
	// If nil, the schedule is persisted to DB only.
	Sched schedule.SchedulerAPI

	// StartRun starts a run of the template version templateVersionID. The
	// run records the version, and its source: local steps read the
	// version's snapshot.
	StartRun func(ctx context.Context, templateVersionID string, req RunRequest) (string, error)
	// StartSweep starts one run of the version per trial under a shared
	// experiment name.
	StartSweep func(ctx context.Context, templateVersionID string, req SweepRequest) ([]string, error)

	NextTime schedule.NextTimeFunc
	GenID    func() string // generates a schedule ID; may be nil
}

// Handler is the Gin HTTP handler for the /pipeline-templates domain.
type Handler struct {
	deps HandlerDeps
}

// NewHandler creates a new Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{deps: deps}
}

// RegisterRoutes mounts all /pipeline-templates routes.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/pipeline-templates", h.list)
	routes.Viewer.GET("/pipeline-templates/:id", h.get)

	routes.Member.POST("/pipeline-templates", h.submit)
	routes.Member.DELETE("/pipeline-templates/:id", h.delete)
	routes.Member.POST("/pipeline-templates/:id/run", h.triggerRun)
	routes.Member.POST("/pipeline-templates/:id/deploy", h.deploy)
	routes.Member.POST("/pipeline-templates/:id/sweep", h.sweep)
}

// GET /pipeline-templates/:id — get one pipeline template version
func (h *Handler) get(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	t, err := h.deps.Templates.Get(c.Request.Context(), projectContext.ID, c.Param("id"))
	if httpx.LookupFailed(c, err, t != nil, "pipeline template version not found") {
		return
	}
	c.JSON(http.StatusOK, NewTemplateResponse(t))
}

// POST /pipeline-templates — submit a new pipeline template
func (h *Handler) submit(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	var req SubmitRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	submission := Submission{YAML: req.YAML, VolumeID: req.VolumeID}
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		submission.CreatedBy = identity.ID
	}
	t, err := h.deps.Service.Submit(c.Request.Context(), projectContext.ID, submission)
	switch {
	case errors.Is(err, ErrInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrVolumeNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrVersionExists):
		httpx.Error(c, http.StatusConflict, err.Error())
	case err != nil:
		httpx.InternalError(c, err)
	default:
		c.JSON(http.StatusCreated, NewTemplateResponse(t))
	}
}

// GET /pipeline-templates — list templates
func (h *Handler) list(c *gin.Context) {
	f := Filter{Name: c.Query("name")}
	f.Limit, f.Offset = httpx.ParseLimitOffset(c)
	projectContext, _ := project.FromContext(c.Request.Context())
	templates, err := h.deps.Templates.List(c.Request.Context(), projectContext.ID, f)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if f.Limit > 0 {
		total, err := h.deps.Templates.Count(c.Request.Context(), projectContext.ID, f)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, f.Limit, total)
	}
	c.JSON(http.StatusOK, NewTemplateResponses(templates))
}

// DELETE /pipeline-templates/:id — delete template and its S3 snapshot
func (h *Handler) delete(c *gin.Context) {
	id := c.Param("id")
	projectContext, _ := project.FromContext(c.Request.Context())

	t, err := h.deps.Templates.Get(c.Request.Context(), projectContext.ID, id)
	if httpx.LookupFailed(c, err, t != nil, "pipeline template not found") {
		return
	}

	// A schedule's foreign key refuses the delete of a version it uses.
	// Runs keep their own YAML and are not checked.
	if err := h.deps.Templates.Delete(c.Request.Context(), projectContext.ID, id); err != nil {
		if errors.Is(err, ErrVersionInUse) {
			msg := "pipeline template version is still referenced by a schedule"
			if sc, findErr := h.deps.Schedules.FindByTemplateVersion(c.Request.Context(), projectContext.ID, id); findErr == nil && sc != nil {
				msg = fmt.Sprintf("pipeline template version is still referenced by schedule %q", sc.Name)
			}
			httpx.Error(c, http.StatusConflict, msg)
			return
		}
		httpx.InternalError(c, err)
		return
	}

	// Snapshot files go only after the row is gone, so a failed delete never
	// leaves a version whose snapshot has been removed (best-effort).
	h.deleteSnapshot(c.Request.Context(), projectContext.ID, t.ID)

	c.Status(http.StatusNoContent)
}

// POST /pipeline-templates/:id/run — trigger an immediate run from a template
func (h *Handler) triggerRun(c *gin.Context) {
	id := c.Param("id")
	projectContext, _ := project.FromContext(c.Request.Context())

	t, err := h.deps.Templates.Get(c.Request.Context(), projectContext.ID, id)
	if httpx.LookupFailed(c, err, t != nil, "pipeline template not found") {
		return
	}

	if storedYAMLInvalid(c, t) {
		return
	}

	var req RunRequest
	_ = c.ShouldBindJSON(&req)

	runID, err := h.deps.StartRun(c.Request.Context(), t.ID, req)
	if err != nil {
		run.WriteError(c, err)
		return
	}

	c.JSON(http.StatusCreated, run.RunCreatedResponse{RunID: runID})
}

// POST /pipeline-templates/:id/sweep — one run per trial of a template version
// under a shared experiment name.
func (h *Handler) sweep(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	t, err := h.deps.Templates.Get(c.Request.Context(), projectContext.ID, c.Param("id"))
	if httpx.LookupFailed(c, err, t != nil, "pipeline template not found") {
		return
	}
	if storedYAMLInvalid(c, t) {
		return
	}

	var req SweepRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	req.Experiment = strings.TrimSpace(req.Experiment)
	if req.Experiment == "" {
		httpx.Error(c, http.StatusBadRequest, "experiment is required")
		return
	}
	if len(req.Runs) == 0 {
		httpx.Error(c, http.StatusBadRequest, "runs must not be empty")
		return
	}

	if len(req.Runs) > MaxSweepRuns {
		httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("a sweep starts at most %d runs, got %d", MaxSweepRuns, len(req.Runs)))
		return
	}

	runIDs, err := h.deps.StartSweep(c.Request.Context(), t.ID, req)
	if err != nil {
		run.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, SweepResponse{Experiment: req.Experiment, RunIDs: runIDs})
}

// storedYAMLInvalid answers 400 when a stored template no longer parses
// under the current pipeline spec (e.g. it was submitted before a field was
// removed). That is fixable by submitting a new version, not a server fault.
func storedYAMLInvalid(c *gin.Context, t *Template) bool {
	_, ok := storedPipeline(c, t)
	return !ok
}

// storedPipeline is storedYAMLInvalid for a caller that needs the pipeline.
func storedPipeline(c *gin.Context, t *Template) (*pipeline.Pipeline, bool) {
	pl, err := pipeline.Parse([]byte(t.YAML))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("template %s v%d is not valid under the current pipeline spec; submit a new version: %v", t.Name, t.Version, err))
		return nil, false
	}
	return pl, true
}

// POST /pipeline-templates/:id/deploy — deploy a template as a schedule
func (h *Handler) deploy(c *gin.Context) {
	id := c.Param("id")
	projectContext, _ := project.FromContext(c.Request.Context())

	t, err := h.deps.Templates.Get(c.Request.Context(), projectContext.ID, id)
	if httpx.LookupFailed(c, err, t != nil, "pipeline template not found") {
		return
	}
	pl, ok := storedPipeline(c, t)
	if !ok {
		return
	}

	var req DeployRequest
	req.Enabled = true
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.Cron == "" {
		httpx.Error(c, http.StatusBadRequest, "cron is required")
		return
	}
	if req.MaxRuns < 0 {
		httpx.Error(c, http.StatusBadRequest, "max_runs must be greater than or equal to 0")
		return
	}

	if err := pl.ValidateParams(req.Params); err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}

	paramsJSON := "{}"
	if req.Params != nil {
		if b, err := json.Marshal(req.Params); err == nil {
			paramsJSON = string(b)
		}
	}

	// Generate schedule ID
	schedID := "sch-" + time.Now().Format("20060102150405.000000000")
	if h.deps.GenID != nil {
		schedID = h.deps.GenID()
	}

	now := time.Now().UTC()
	// The schedule references the version by id only; each fire reads the
	// version's YAML and snapshot.
	sc := &schedule.Schedule{
		ID:         schedID,
		ProjectID:  projectContext.ID,
		Name:       t.Name,
		VersionID:  t.ID,
		Enabled:    req.Enabled,
		MaxRuns:    req.MaxRuns,
		ParamsJSON: paramsJSON,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := schedule.ApplyCron(sc, req.Cron, now, h.deps.NextTime); err != nil {
		schedule.WriteCronError(c, err)
		return
	}
	if err := h.deps.Schedules.Create(c.Request.Context(), sc); err != nil {
		httpx.InternalError(c, err)
		return
	}
	if h.deps.Sched != nil && sc.Enabled {
		_ = h.deps.Sched.Add(sc)
	}

	c.JSON(http.StatusCreated, schedule.NewScheduleResponse(sc))
}

// deleteSnapshot removes a version's objects (best-effort).
func (h *Handler) deleteSnapshot(ctx context.Context, projectID, versionID string) {
	_ = storage.DeletePrefix(ctx, h.deps.Store, objectkey.Snapshot(projectID, versionID))
}
