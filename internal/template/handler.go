package template

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/storage"
)

// HandlerDeps holds all external dependencies for the pipeline template handler.
type HandlerDeps struct {
	Templates Repository
	Volumes   notebook.VolumeRepository
	Notebooks notebook.Repository
	Schedules schedule.Repository
	Store     storage.Store
	// Workspace reads a notebook volume's live workspace files, for
	// snapshotting local-source pipeline steps into object storage.
	Workspace notebook.WorkspaceReader
	// Sched keeps the in-memory Scheduler in sync when a deploy creates a schedule.
	// If nil, the schedule is persisted to DB only.
	Sched schedule.SchedulerAPI

	Parse func(yaml []byte) (*pipeline.Pipeline, error)
	// ValidatePipeline is the installation runtime's pipeline gate
	// (pipeline.RuntimeValidator): a version it rejects is not stored.
	ValidatePipeline func(*pipeline.Pipeline) error
	// StartRun starts a run of the template version templateVersionID. The
	// run records the version, and its source: local steps read the
	// version's snapshot.
	StartRun func(ctx context.Context, templateVersionID string, params map[string]any) (string, error)
	// StartSweep starts one run of the version per trial under a shared
	// experiment name.
	StartSweep func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error)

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

	if strings.TrimSpace(req.YAML) == "" {
		httpx.Error(c, http.StatusBadRequest, "yaml is required")
		return
	}

	pl, err := h.deps.Parse([]byte(req.YAML))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("invalid pipeline yaml: %s", err))
		return
	}
	if strings.TrimSpace(pl.Metadata.Name) == "" {
		httpx.Error(c, http.StatusBadRequest, "metadata.name is required in pipeline yaml")
		return
	}
	if err := h.deps.ValidatePipeline(pl); err != nil {
		httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("invalid pipeline for this runtime: %s", err))
		return
	}

	// The write order is the commit rule: allocate the version, upload the
	// snapshot, then create the row. The row is the commit point; a failure
	// before it leaves at most unreferenced objects under the project's
	// snapshot prefix, which project delete removes.
	// A version the author wrote (metadata.version) is taken as given;
	// otherwise the template gets its next one. The number lives on the row
	// only: the YAML is stored as submitted.
	version := pl.Metadata.Version
	if version == 0 {
		version, err = h.deps.Templates.NextVersion(c.Request.Context(), projectContext.ID, pl.Metadata.Name)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
	} else {
		exists, err := h.deps.Templates.VersionExists(c.Request.Context(), projectContext.ID, pl.Metadata.Name, version)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		if exists {
			httpx.Error(c, http.StatusConflict, fmt.Sprintf("pipeline template %q version %d already exists; change metadata.version, or remove it to get the next version", pl.Metadata.Name, version))
			return
		}
	}

	// Steps that read source: local run from a snapshot of the volume's
	// files, taken now. A pipeline without them has no snapshot.
	snapshotID := ""
	if pipeline.UsesSnapshot(pl) {
		if req.VolumeID == "" {
			httpx.Error(c, http.StatusBadRequest, "volume_id is required when pipeline has local source steps")
			return
		}

		vol, err := h.deps.Volumes.Get(c.Request.Context(), projectContext.ID, req.VolumeID)
		if httpx.LookupFailed(c, err, vol != nil, "volume not found") {
			return
		}

		snapshotID = uuid.New().String()
		if err := h.uploadSnapshot(c.Request.Context(), projectContext.ID, snapshotID, vol, snapshotPaths(pl)); err != nil {
			httpx.InternalError(c, err, "snapshot upload failed")
			return
		}
	}

	t := &Template{
		ProjectID:   projectContext.ID,
		ID:          uuid.New().String(),
		Name:        pl.Metadata.Name,
		Version:     version,
		Description: pl.Metadata.Description,
		Tags:        pl.Metadata.Tags,
		YAML:        req.YAML,
		SnapshotID:  snapshotID,
		VolumeID:    req.VolumeID,
		CreatedAt:   time.Now().UTC(),
	}
	if err := h.deps.Templates.Create(c.Request.Context(), t); err != nil {
		if errors.Is(err, ErrVersionExists) {
			httpx.Error(c, http.StatusConflict, "concurrent submit conflict, please retry")
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusCreated, NewTemplateResponse(t))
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
	if t.SnapshotID != "" {
		h.deleteSnapshot(c.Request.Context(), projectContext.ID, t.SnapshotID)
	}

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

	runID, err := h.deps.StartRun(c.Request.Context(), t.ID, req.Params)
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

	trials := make([]map[string]any, 0, len(req.Runs))
	for _, r := range req.Runs {
		trials = append(trials, r.Params)
	}
	runIDs, err := h.deps.StartSweep(c.Request.Context(), t.ID, req.Experiment, trials)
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
	if _, err := pipeline.Parse([]byte(t.YAML)); err != nil {
		httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("template %s v%d is not valid under the current pipeline spec; submit a new version: %v", t.Name, t.Version, err))
		return true
	}
	return false
}

// POST /pipeline-templates/:id/deploy — deploy a template as a schedule
func (h *Handler) deploy(c *gin.Context) {
	id := c.Param("id")
	projectContext, _ := project.FromContext(c.Request.Context())

	t, err := h.deps.Templates.Get(c.Request.Context(), projectContext.ID, id)
	if httpx.LookupFailed(c, err, t != nil, "pipeline template not found") {
		return
	}
	if storedYAMLInvalid(c, t) {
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

// snapshotPaths returns the files a template snapshot holds: the entry
// point and deps of every step that reads the snapshot
// (pipeline.Run.UsesSnapshot).
func snapshotPaths(pl *pipeline.Pipeline) []string {
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for _, step := range pl.Spec.Steps {
		if !step.Run.UsesSnapshot() {
			continue
		}
		add(step.Run.Path)
		for _, dep := range step.Run.Deps {
			add(dep)
		}
	}
	return paths
}

// deleteSnapshot removes a snapshot's objects (best-effort).
func (h *Handler) deleteSnapshot(ctx context.Context, projectID, snapshotID string) {
	_ = storage.DeletePrefix(ctx, h.deps.Store, objectkey.Snapshot(projectID, snapshotID))
}

// DeleteSnapshotFiles deletes rel inside the files of snapshot id ("" is all
// of them) for the Files page. Files of a snapshot a version has are refused
// with a storage.InUseError: they go with the version. found is false when
// there is nothing at rel.
func DeleteSnapshotFiles(ctx context.Context, templates Repository, store storage.Store, projectID, id, rel string) (found bool, err error) {
	versions, err := AllVersions(ctx, templates, projectID)
	if err != nil {
		return false, err
	}
	for _, t := range versions {
		if t.SnapshotID == id {
			return false, &storage.InUseError{Reason: fmt.Sprintf("template %s v%d runs from these files; delete that version instead", t.Name, t.Version)}
		}
	}
	return storage.DeletePath(ctx, store, objectkey.Snapshot(projectID, id)+rel)
}

// AllVersions returns every template version of the project.
func AllVersions(ctx context.Context, templates Repository, projectID string) ([]*Template, error) {
	return templates.List(ctx, projectID, Filter{Limit: math.MaxInt32})
}

// uploadSnapshot copies local source files/directories into object storage under the snapshot prefix.
// Files are stored at objectkey.Snapshot(p, id)+rel; directories are walked and stored preserving structure.
func (h *Handler) uploadSnapshot(ctx context.Context, projectID, snapshotID string, vol *notebook.NotebookVolume, paths []string) error {
	prefix := strings.TrimSuffix(objectkey.Snapshot(projectID, snapshotID), "/")
	for _, rel := range paths {
		rel = filepath.ToSlash(strings.TrimSpace(rel))
		rel = strings.TrimSuffix(rel, "/")

		isDir, size, err := h.deps.Workspace.Stat(ctx, vol, rel)
		if err != nil {
			return fmt.Errorf("stat %s: %w", rel, err)
		}

		if isDir {
			files, err := h.deps.Workspace.ListFiles(ctx, vol, rel)
			if err != nil {
				return fmt.Errorf("list dir %s: %w", rel, err)
			}
			for _, wf := range files {
				subPath := rel + "/" + wf.Rel
				if err := h.uploadSnapshotFile(ctx, vol, subPath, prefix+"/"+subPath, wf.Size); err != nil {
					return err
				}
			}
			continue
		}
		if err := h.uploadSnapshotFile(ctx, vol, rel, prefix+"/"+rel, size); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) uploadSnapshotFile(ctx context.Context, vol *notebook.NotebookVolume, path, key string, size int64) error {
	f, err := h.deps.Workspace.Open(ctx, vol, path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	if err := h.deps.Store.Put(ctx, key, f, size); err != nil {
		return fmt.Errorf("upload %s: %w", path, err)
	}
	return nil
}
