package execplane

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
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
// (write-once by name, 409 on a repeat), files (a path names what a repeat
// writes or deletes), MCP (JSON-RPC, not a REST mutation:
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
	p.registerFileRoutes(unrecorded)
	browser := r.Group("/projects/:project_id")
	handlers.serving.RegisterProxyRoutes(browser)
	handlers.tensorboard.RegisterProxyRoutes(browser)
	handlers.notebook.RegisterProxyRoutes(browser)
	return r
}

type memberProjectHandlers struct {
	serving     *serving.Handler
	tensorboard *tensorboard.Handler
	notebook    *notebook.Handler
}

// registerMemberProjectRoutes registers the Member-owned JSON API domains
// (runs, credentials, alerts, schedules, serving, TensorBoards, notebooks and their
// executions, MLflow, templates) on the Member
// project router.
func (p *App) registerMemberProjectRoutes(routes project.RoleRoutes) memberProjectHandlers {
	run.NewHandler(run.HandlerDeps{
		Runs:  p.repos.Run,
		Steps: p.repos.Step,
		Submit: func(ctx context.Context, req run.SubmitRequest) (string, error) {
			return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{
				YAML: req.YAML, Params: req.Params, Experiment: req.Experiment, Name: req.Name,
				OperationID: projectclient.OperationID(ctx),
			})
		},
		Cancel: p.CancelRun,
		Rerun: func(ctx context.Context, projectID, runID string) (string, error) {
			return p.runs.RerunRun(ctx, projectID, runID, projectclient.OperationID(ctx))
		},
		Retry:     p.RetryRun,
		Stats:     p.stats,
		StepLog:   p.stepLog,
		Artifacts: &piperArtifacts{p: p},
		Hooks:     &piperRunHooks{p: p},
	}).RegisterRoutes(routes)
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
		Logs:     p.serving.manager.Logs,
	})
	servingHandler.RegisterRoutes(routes)

	tensorboardHandler := tensorboard.NewHandler(tensorboard.HandlerDeps{
		Repo:    p.repos.TensorBoard,
		Start:   p.startTensorBoard,
		Restart: p.restartTensorBoard,
		Delete:  p.tensorboards.Delete,
		Logs:    p.tensorboards.Logs,
	})
	tensorboardHandler.RegisterRoutes(routes)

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
		Logs:             p.notebookManager.Logs,
	})
	notebookHandler.RegisterRoutes(routes)

	// docs/design/jupyter-mcp-execution.md Phase 1 — Notebook
	// execution REST API (§7). It returns actor ids only; the UI resolves
	// names from the project's members (the Member reads no user directory).
	execution.NewHandler(p.notebookExecutions).RegisterRoutes(routes)

	runrequest.NewHandler(p.runRequests).RegisterRoutes(routes)
	experimentchart.NewHandler(experimentchart.NewService(p.repos.ExperimentChart)).RegisterRoutes(routes)

	mlflow.NewHandler(mlflow.HandlerDeps{
		Repo:        p.repos.Mlflow,
		Outbox:      p.repos.Outbox,
		Clients:     p.mlflowClients,
		Credentials: p.credentials,
		Runs:        p.repos.Run,
		Outbound:    p.cfg.Outbound,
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
		StartRun: func(ctx context.Context, templateVersionID string, req template.RunRequest) (string, error) {
			return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{TemplateVersionID: templateVersionID, Name: req.Name, Params: req.Params, OperationID: projectclient.OperationID(ctx)})
		},
		StartSweep: func(ctx context.Context, templateVersionID string, req template.SweepRequest) ([]string, error) {
			projectContext, _ := project.FromContext(ctx)
			return p.runs.StartSweep(ctx, projectContext.ID, sweepOf(runrequest.Start{TemplateVersionID: templateVersionID, Experiment: req.Experiment, Runs: req.Runs, OperationID: projectclient.OperationID(ctx)}))
		},
		NextTime: runlifecycle.NextScheduleTime,
		GenID:    runlifecycle.GenScheduleID,
	}).RegisterRoutes(routes)

	return memberProjectHandlers{serving: servingHandler, tensorboard: tensorboardHandler, notebook: notebookHandler}
}

// sweepOf is s as the run lifecycle takes it.
func sweepOf(s runrequest.Start) runlifecycle.SweepRequest {
	trials := make([]runlifecycle.Trial, 0, len(s.Runs))
	for _, r := range s.Runs {
		trials = append(trials, runlifecycle.Trial{Name: r.Name, Params: r.Params})
	}
	return runlifecycle.SweepRequest{TemplateVersionID: s.TemplateVersionID, Experiment: s.Experiment, Trials: trials, OperationID: s.OperationID}
}
