package execplane

import (
	"context"
	"net/http"
	"time"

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
// The JSON API domains register on role groups composed here once
// (project.RoleRoutes): each checks the route's role and only then enters
// the idempotency middleware (projectclient.RecordMutations). Uploads
// (write-once by name, 409 on a repeat), MCP (JSON-RPC, not a REST mutation:
// its responses carry notebook content, and the tools that create an
// execution take their own idempotency_key) and the event stream use role
// groups without it; the browser proxies are registered on their own group.
func (p *App) newMemberProjectRouter() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), httpx.LimitRequestBody(httpx.MaxRequestBodyBytes, isBlobRoute))
	projectAPI := r.Group("/api/projects/:project_id")
	// Role check, then recorder, then handler. A refused request never
	// reaches the recorder. Recovery sits inside it, so a handler that
	// panics leaves a recorded 500, like any other failure.
	handlers := p.registerMemberProjectRoutes(project.NewRoleRoutes(projectAPI,
		projectclient.RecordMutations(p.ctx, p.repos.ProjectMutation), gin.Recovery()))
	// docs/design/jupyter-mcp-execution.md Phase 2 — the MCP endpoint
	// (§8). The Home authenticates the caller and checks the Origin/Host
	// policy on its MCP route before relaying; this handler keeps protocol
	// and session handling.
	unrecorded := project.NewRoleRoutes(projectAPI)
	p.notebookMCP.RegisterRoutes(unrecorded.Viewer)
	unrecorded.Viewer.GET("/events", p.projectEvents)
	p.registerUploadRoutes(unrecorded)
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
// executions, viewers, MLflow, templates) on the Member
// project router.
func (p *App) registerMemberProjectRoutes(routes project.RoleRoutes) memberProjectHandlers {
	run.NewHandler(run.HandlerDeps{
		Runs:  p.repos.Run,
		Steps: p.repos.Step,
		Submit: func(ctx context.Context, req run.SubmitRequest) (string, error) {
			return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{
				YAML: req.YAML, Params: req.Params, Vars: req.Vars, Experiment: req.Experiment,
				OperationID: projectclient.OperationID(ctx),
			})
		},
		Cancel: p.CancelRun,
		Rerun: func(ctx context.Context, projectID, runID string, failedOnly bool) (string, error) {
			return p.runs.RerunRun(ctx, projectID, runID, failedOnly, projectclient.OperationID(ctx))
		},
		RetryStep: func(ctx context.Context, projectID, runID, stepName string) (string, error) {
			return p.runs.RetryStep(ctx, projectID, runID, stepName, projectclient.OperationID(ctx))
		},
		Stats:     p.stats,
		Artifacts: &piperArtifacts{p: p},
		Hooks:     &piperRunHooks{p: p},
	}).RegisterRoutes(routes)
	// The Log Viewer's degraded notice: the same StatsStatus the system
	// GET /system/backends reports, for project viewers.
	routes.Viewer.GET("/stats/capabilities", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.statsStatus())
	})
	// The settings of the Member that owns the project (its runtime, its
	// integrations switches), for the forms and notices of project pages.
	routes.Viewer.GET("/system-settings", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Settings())
	})

	credential.NewHandler(p.credentials).RegisterRoutes(routes)
	alerting.NewHandler(p.alerts).RegisterRoutes(routes)

	schedule.NewHandler(schedule.HandlerDeps{
		Schedules: p.repos.Schedule,
		Runs:      p.repos.Run,
		Parse: func(yaml []byte) (*pipeline.Pipeline, error) {
			return p.Parse(yaml)
		},
		Sched:    p.scheduler,
		NextTime: runlifecycle.NextScheduleTime,
		Backfill: func(ctx context.Context, projectID, id string, from, to time.Time) ([]string, error) {
			return p.runs.BackfillSchedule(ctx, projectID, id, from, to, projectclient.OperationID(ctx))
		},
		GenID: runlifecycle.GenScheduleID,
	}).RegisterRoutes(routes)

	servingHandler := serving.NewHandler(serving.HandlerDeps{
		Services: p.repos.Serving,
		Deploy:   p.DeployService,
		Stop:     p.StopService,
		Restart:  p.RestartService,
		Delete:   p.DeleteService,
		Proxy:    p.serving.proxy,
	})
	servingHandler.RegisterRoutes(routes)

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
	notebookHandler.RegisterRoutes(routes)

	// docs/design/jupyter-mcp-execution.md Phase 1 — Kernel session / Notebook
	// execution REST API (§7). It returns actor ids only; the UI resolves
	// names from the project's members (the Member reads no user directory).
	execution.NewHandler(p.notebookExecutions).RegisterRoutes(routes)

	viewerHandler := viewer.NewHandler(p.viewers, p.repos.Viewer)
	viewerHandler.RegisterRoutes(routes)

	mlflow.NewHandler(mlflow.HandlerDeps{
		Repo:              p.repos.Mlflow,
		Outbox:            p.repos.Outbox,
		Clients:           p.mlflowClients,
		Credentials:       p.credentials,
		Runs:              p.repos.Run,
		DispatcherEnabled: p.cfg.Integrations.Mlflow.Enabled,
		Outbound:          p.cfg.Outbound,
	}).RegisterRoutes(routes)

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
			return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{TemplateVersionID: templateVersionID, Params: params, OperationID: projectclient.OperationID(ctx)})
		},
		StartSweep: func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error) {
			projectContext, _ := project.FromContext(ctx)
			return p.runs.StartSweep(ctx, projectContext.ID, runlifecycle.SweepRequest{TemplateVersionID: templateVersionID, Experiment: experiment, Trials: trials, OperationID: projectclient.OperationID(ctx)})
		},
		NextTime: runlifecycle.NextScheduleTime,
		GenID:    runlifecycle.GenScheduleID,
	}).RegisterRoutes(routes)

	return memberProjectHandlers{serving: servingHandler, notebook: notebookHandler, viewer: viewerHandler}
}
