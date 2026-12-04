package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/pkg/alerting"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/integration/mlflow"
	"github.com/loykin/piper/pkg/notebook"
	"github.com/loykin/piper/pkg/notebook/execution"
	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/schedule"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/serving"
	"github.com/loykin/piper/pkg/storage"
	"github.com/loykin/piper/pkg/template"
	"github.com/loykin/piper/pkg/viewer"
	viewerhtml "github.com/loykin/piper/pkg/viewer/driver/html"
	viewertb "github.com/loykin/piper/pkg/viewer/driver/tensorboard"
)

// newMemberProjectRouter is reachable only through the authenticated Member
// tunnel. The caller injects project.Context and identity before dispatch,
// so this router deliberately has no user authentication or Home directory
// middleware and cannot be mounted as a public HTTP server.
func (p *App) newMemberProjectRouter() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), limitRequestBody(maxRequestBodyBytes))
	projectAPI := r.Group("/projects/:project_id")
	projectAPI.GET("/runs/:id/artifacts/*path", func(c *gin.Context) {
		fullPath := strings.TrimPrefix(c.Param("path"), "/")
		parts := strings.SplitN(fullPath, "/", 2)
		step, rest := parts[0], ""
		if len(parts) == 2 {
			rest = parts[1]
		}
		(&piperArtifacts{p: p}).ServeDownload(c.Writer, c.Request, c.Param("id"), step, rest)
	})
	viewerMgr := viewer.NewManager(p.repos.Viewer, p.store, p.cfg.OutputDir)
	viewerMgr.SetStorageDiagnostics(p.runStorageBackend, p.storageIdentity)
	viewerMgr.RegisterDriver(viewertb.New())
	viewerMgr.RegisterDriver(viewerhtml.New())
	handlers := p.registerMemberProjectRoutes(projectAPI, viewerMgr, func(ctx context.Context, yaml string, params map[string]any, vars BuiltinVars, experiment string) (string, error) {
		return p.runs.StartRunFromAPI(ctx, yaml, params, vars, experiment)
	}, func(ctx context.Context, yaml, experiment string, trials []map[string]any) ([]string, error) {
		projectContext, _ := project.FromContext(ctx)
		runs := make([]run.SweepTrial, 0, len(trials))
		for _, params := range trials {
			runs = append(runs, run.SweepTrial{Params: params})
		}
		resp, err := p.runs.StartSweep(ctx, projectContext.ID, run.SweepRequest{YAML: yaml, Experiment: experiment, Runs: runs})
		return resp.RunIDs, err
	})
	p.registerMemberStorageRoutes(projectAPI)
	handlers.serving.RegisterProxyRoutes(projectAPI)
	handlers.notebook.RegisterProxyRoutes(projectAPI)
	handlers.viewer.RegisterProxyRoutes(projectAPI)
	return r
}

type memberProjectHandlers struct {
	serving  *serving.Handler
	notebook *notebook.Handler
	viewer   *viewer.Handler
}

// registerMemberProjectRoutes is the composition root for Member-owned JSON
// API domains (schedules, credentials, serving, notebook, viewer, templates).
// Home mounts the same handlers after its ownership-aware relay middleware so
// Local Member projects still execute in-process; a remote Member mounts them
// only on its private tunnel router.
//
// Storage is deliberately NOT registered here — it's wired separately via
// registerMemberStorageRoutes so Home can relay it through the streaming
// path (relayRemoteProjectHTTP) instead of the buffered one (relayRemoteProject)
// this group uses. Storage object payloads are unbounded blobs; the rest of
// this group is small JSON that benefits from relayRemoteProject's
// Idempotency-Key replay/conflict protection.
func (p *App) registerMemberProjectRoutes(projectAPI *gin.RouterGroup, viewerMgr *viewer.Manager, startRun func(context.Context, string, map[string]any, BuiltinVars, string) (string, error), startSweep func(context.Context, string, string, []map[string]any) ([]string, error)) memberProjectHandlers {
	credential.NewHandler(p.credentials).RegisterRoutes(projectAPI)
	if p.alerts != nil {
		alerting.NewHandler(p.alerts).RegisterRoutes(projectAPI)
	}

	schedule.NewHandler(schedule.HandlerDeps{
		Schedules: p.repos.Schedule,
		Runs:      p.repos.Run,
		Parse: func(yaml []byte) (*pipeline.Pipeline, error) {
			return p.Parse(yaml)
		},
		Sched:    p.scheduler,
		NextTime: runlifecycle.NextScheduleTime,
		Backfill: p.BackfillSchedule,
		GenID:    runlifecycle.GenScheduleID,
	}).RegisterRoutes(projectAPI)

	servingHandler := serving.NewHandler(serving.HandlerDeps{
		Services: p.repos.Serving,
		Deploy:   p.DeployService,
		Stop:     p.StopService,
		Restart:  p.RestartService,
		Delete:   p.DeleteService,
		Proxy:    p.serving.proxy,
	})
	servingHandler.RegisterRoutes(projectAPI)

	notebookHandler := notebook.NewHandler(notebook.HandlerDeps{
		Notebooks:        p.repos.Notebook,
		Volumes:          p.repos.NotebookVolume,
		Workspace:        p.nbWorkspace,
		Create:           p.notebookManager.Create,
		CreateWithVolume: p.notebookManager.CreateWithVolume,
		Stop:             p.notebookManager.Stop,
		Restart:          p.notebookManager.Restart,
		Delete:           p.notebookManager.Delete,
		PurgeVolume:      p.notebookManager.PurgeVolume,
	})
	notebookHandler.RegisterRoutes(projectAPI)

	// docs/design/jupyter-mcp-execution.md Phase 1 — Kernel session / Notebook
	// execution REST API (§7). Registered here, not on its own group, so it
	// gets the exact same Home relay / Local-Member-in-process treatment
	// every other domain in this composition root gets — see this
	// function's doc comment. Guarded like alerting above: nil when the
	// embedding Repos didn't supply a NotebookExecution repository.
	if p.notebookExecutions != nil {
		execution.NewHandler(p.notebookExecutions, p.cfg.Auth.UserDirectory).RegisterRoutes(projectAPI)
	}
	// docs/design/jupyter-mcp-execution.md Phase 2 — read-only MCP endpoint
	// (§8). Registered the same way as the execution REST handler right
	// above, so it gets the same Home relay / Local-Member-in-process
	// treatment and the same project.Require(...ProjectRoleViewer) floor
	// already applied by the caller in serve.go. nil unless cfg.MCP.Enabled
	// (piper.go's New only constructs it in that case).
	if p.notebookMCP != nil {
		p.notebookMCP.RegisterRoutes(projectAPI)
	}

	viewerHandler := viewer.NewHandler(viewerMgr, p.repos.Viewer)
	viewerHandler.RegisterRoutes(projectAPI)

	mlflow.NewHandler(mlflow.HandlerDeps{
		Repo:              p.repos.Mlflow,
		Outbox:            p.repos.Outbox,
		Clients:           p.mlflowClients,
		Credentials:       p.credentials,
		DispatcherEnabled: p.cfg.Integrations.Mlflow.Enabled,
	}).RegisterRoutes(projectAPI)

	template.NewHandler(template.HandlerDeps{
		Templates:       p.repos.PipelineTemplate,
		Volumes:         p.repos.NotebookVolume,
		Notebooks:       p.repos.Notebook,
		Schedules:       p.repos.Schedule,
		Store:           p.store,
		StorageURL:      p.storageURL,
		StorageToken:    p.cfg.Storage.Token,
		StorageIdentity: p.storageIdentity,
		Workspace:       p.nbWorkspace,
		Sched:           p.scheduler,
		Parse: func(yaml []byte) (*pipeline.Pipeline, error) {
			return p.Parse(yaml)
		},
		StartRun:   startRun,
		StartSweep: startSweep,
		NextTime:   runlifecycle.NextScheduleTime,
		GenID:      runlifecycle.GenScheduleID,
	}).RegisterRoutes(projectAPI)

	return memberProjectHandlers{serving: servingHandler, notebook: notebookHandler, viewer: viewerHandler}
}

func (p *App) registerMemberStorageRoutes(projectAPI *gin.RouterGroup) {
	projectStorage := projectAPI.Group("/storage")
	projectStorageMember := projectStorage.Group("", func(c *gin.Context) {
		projectContext, _ := project.FromContext(c.Request.Context())
		if projectContext.Role < security.ProjectRoleMember {
			c.JSON(http.StatusForbidden, gin.H{"error": "member role required"})
			c.Abort()
			return
		}
		c.Next()
	})
	projectStorageMember.POST("/objects", func(c *gin.Context) {
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing file"})
			return
		}
		defer func() { _ = file.Close() }()
		key := strings.TrimSpace(c.PostForm("key"))
		if key == "" {
			key = header.Filename
		}
		if err := p.UploadStorageObject(c.Request.Context(), key, file, header.Size); err != nil {
			if p.store == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
			} else {
				httpx.InternalError(c, err)
			}
			return
		}
		c.JSON(http.StatusOK, gin.H{"key": key})
	})
	projectStorage.GET("/objects", func(c *gin.Context) {
		limit, offset := httpx.ParseLimitOffset(c)
		objects, total, err := p.ListStorageObjects(c.Request.Context(), c.Query("prefix"), limit, offset)
		if err != nil {
			if p.store == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
			} else {
				httpx.InternalError(c, err)
			}
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
		c.JSON(http.StatusOK, objects)
	})
	projectStorage.GET("/objects/*key", func(c *gin.Context) {
		key := objectKeyParam(c)
		if key == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing key"})
			return
		}
		rc, filename, err := p.OpenStorageObject(c.Request.Context(), key)
		if err != nil {
			switch {
			case errors.Is(err, storage.ErrNotFound):
				c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			case p.store == nil:
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
			default:
				httpx.InternalError(c, err)
			}
			return
		}
		defer func() { _ = rc.Close() }()
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, rc)
	})
	projectStorageMember.DELETE("/objects/*key", func(c *gin.Context) {
		key := objectKeyParam(c)
		if key == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing key"})
			return
		}
		if err := p.DeleteStorageObject(c.Request.Context(), key); err != nil {
			if p.store == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
			} else {
				httpx.InternalError(c, err)
			}
			return
		}
		c.Status(http.StatusNoContent)
	})
}

// objectKeyParam reads an object key from the `/storage/objects/*key`
// catch-all, which keeps its slashes (keys are folder-like paths).
func objectKeyParam(c *gin.Context) string {
	return strings.TrimSpace(strings.TrimPrefix(c.Param("key"), "/"))
}
