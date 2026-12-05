package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/pkg/alerting"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/integration/mlflow"
	"github.com/loykin/piper/pkg/notebook"
	"github.com/loykin/piper/pkg/notebook/execution"
	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/schedule"
	"github.com/loykin/piper/pkg/serving"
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
	handlers := p.registerMemberProjectRoutes(projectAPI, viewerMgr, func(ctx context.Context, templateVersionID string, params map[string]any) (string, error) {
		return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{TemplateVersionID: templateVersionID, Params: params})
	}, func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error) {
		projectContext, _ := project.FromContext(ctx)
		resp, err := p.runs.StartSweep(ctx, projectContext.ID, runlifecycle.SweepRequest{TemplateVersionID: templateVersionID, Experiment: experiment, Trials: trials})
		return resp.RunIDs, err
	})
	p.registerUploadRoutes(projectAPI)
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
// Uploads are deliberately NOT registered here — they're wired separately
// via registerUploadRoutes so Home can relay them through the streaming
// path (relayRemoteProjectHTTP) instead of the buffered one (relayRemoteProject)
// this group uses. Upload payloads are unbounded blobs; the rest of this
// group is small JSON that benefits from relayRemoteProject's
// Idempotency-Key replay/conflict protection.
//
// startRun and startSweep start runs of a template version; the Home routes
// them through the Member client, a remote Member calls its run lifecycle.
func (p *App) registerMemberProjectRoutes(projectAPI *gin.RouterGroup, viewerMgr *viewer.Manager, startRun func(ctx context.Context, templateVersionID string, params map[string]any) (string, error), startSweep func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error)) memberProjectHandlers {
	credential.NewHandler(p.credentials).RegisterRoutes(projectAPI)
	alerting.NewHandler(p.alerts).RegisterRoutes(projectAPI)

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
	// function's doc comment.
	execution.NewHandler(p.notebookExecutions, p.cfg.Auth.UserDirectory).RegisterRoutes(projectAPI)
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
