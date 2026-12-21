package execplane

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/viewer"
)

// newMemberProjectRouter is the Member's project router: every
// project-owned route, the run domain included. Only the Member endpoint
// reaches it (membertunnel.Endpoint, through localMemberClient), after
// verifying the call's signed delegation; the endpoint's caller injects
// project.Context and the actor identity from that delegation. It therefore
// has no user authentication or directory middleware and is never mounted
// on a listener. The Home relays every project path it does not serve
// itself here, for a Local and a remote owner alike
// (docs/design/control-execution-split.md §1).
//
// Each route has exactly one public path, the one the Home relays
// unchanged: the JSON API (the MCP endpoint and the event stream included)
// under /api/projects/{p}/…, the browser proxies under /projects/{p}/…. The
// other form of a path answers 404 here.
//
// The JSON API domains sit behind the idempotency middleware
// (projectclient.RecordMutations). Uploads (write-once by name, 409 on a
// repeat), the event stream and the browser proxies are registered beside
// it and are not recorded.
func (p *App) newMemberProjectRouter() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), httpx.LimitRequestBody(httpx.MaxRequestBodyBytes, isBlobRoute))
	projectAPI := r.Group("/api/projects/:project_id")
	recorded := projectAPI.Group("", projectclient.RecordMutations(p.repos.ProjectMutation))
	handlers := p.registerMemberProjectRoutes(recorded)
	projectAPI.GET("/events", p.projectEvents)
	p.registerUploadRoutes(projectAPI)
	browser := r.Group("/projects/:project_id")
	handlers.serving.RegisterProxyRoutes(browser)
	handlers.notebook.RegisterProxyRoutes(browser)
	handlers.viewer.RegisterProxyRoutes(browser)
	return r
}

type memberProjectHandlers struct {
	serving  *serving.Handler
	notebook *notebook.Handler
	viewer   *viewer.Handler
}

// registerMemberProjectRoutes registers the Member-owned JSON API domains
// (runs, credentials, alerts, schedules, serving, notebooks and their
// executions and MCP endpoint, viewers, MLflow, templates) on the Member
// project router.
func (p *App) registerMemberProjectRoutes(projectAPI *gin.RouterGroup) memberProjectHandlers {
	run.NewHandler(run.HandlerDeps{
		Runs:  p.repos.Run,
		Steps: p.repos.Step,
		Submit: func(ctx context.Context, projectID, idempotencyKey string, req run.SubmitRequest) (string, error) {
			return p.runs.SubmitRun(ctx, projectID, idempotencyKey, runlifecycle.RunRequest{
				YAML: req.YAML, Params: req.Params, Vars: req.Vars, Experiment: req.Experiment,
			})
		},
		Cancel:    p.CancelRun,
		Rerun:     p.RerunRun,
		RetryStep: p.RetryStep,
		Stats:     p.stats,
		Artifacts: &piperArtifacts{p: p},
		Hooks:     &piperRunHooks{p: p},
	}).RegisterRoutes(projectAPI)
	// The Log Viewer's degraded notice: the same StatsStatus the system
	// GET /system/backends reports, for project viewers.
	projectAPI.GET("/stats/capabilities", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.statsStatus())
	})
	// The settings of the Member that owns the project (its runtime, its
	// integrations switches), for the forms and notices of project pages.
	projectAPI.GET("/system-settings", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Settings())
	})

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
	// execution REST API (§7). It returns actor ids only; the UI resolves
	// names from the project's members (the Member reads no user directory).
	execution.NewHandler(p.notebookExecutions).RegisterRoutes(projectAPI)
	// docs/design/jupyter-mcp-execution.md Phase 2 — the MCP endpoint
	// (§8). The Home authenticates the caller and checks the Origin/Host
	// policy on its MCP route before relaying; this handler keeps protocol
	// and session handling.
	p.notebookMCP.RegisterRoutes(projectAPI)

	viewerHandler := viewer.NewHandler(p.viewers, p.repos.Viewer)
	viewerHandler.RegisterRoutes(projectAPI)

	mlflow.NewHandler(mlflow.HandlerDeps{
		Repo:              p.repos.Mlflow,
		Outbox:            p.repos.Outbox,
		Clients:           p.mlflowClients,
		Credentials:       p.credentials,
		Runs:              p.repos.Run,
		DispatcherEnabled: p.cfg.Integrations.Mlflow.Enabled,
		Outbound:          p.cfg.Outbound,
	}).RegisterRoutes(projectAPI)

	template.NewHandler(template.HandlerDeps{
		Templates: p.repos.PipelineTemplate,
		Volumes:   p.repos.NotebookVolume,
		Notebooks: p.repos.Notebook,
		Schedules: p.repos.Schedule,
		Store:     p.store,
		Workspace: p.nbWorkspace,
		Sched:     p.scheduler,
		Parse: func(yaml []byte) (*pipeline.Pipeline, error) {
			return p.Parse(yaml)
		},
		ValidatePipeline: p.pipelineValidator.ValidatePipeline,
		StartRun: func(ctx context.Context, templateVersionID string, params map[string]any) (string, error) {
			return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{TemplateVersionID: templateVersionID, Params: params})
		},
		StartSweep: func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error) {
			projectContext, _ := project.FromContext(ctx)
			return p.runs.StartSweep(ctx, projectContext.ID, runlifecycle.SweepRequest{TemplateVersionID: templateVersionID, Experiment: experiment, Trials: trials})
		},
		NextTime: runlifecycle.NextScheduleTime,
		GenID:    runlifecycle.GenScheduleID,
	}).RegisterRoutes(projectAPI)

	return memberProjectHandlers{serving: servingHandler, notebook: notebookHandler, viewer: viewerHandler}
}
