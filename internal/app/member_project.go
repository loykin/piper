package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/memberclient"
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
)

// newMemberProjectRouter is the Member's project router: every
// project-owned route except the run API (still the typed Member RPC until
// S6d). Only the Member endpoint reaches it (membertunnel.Endpoint, through
// localMemberClient), after verifying the call's signed delegation; the
// endpoint's caller injects project.Context and the actor identity from
// that delegation. It therefore has no user authentication or directory
// middleware and is never mounted on a listener. The Home relays every
// project path it does not serve itself here, for a Local and a remote
// owner alike (docs/design/control-execution-split.md §1).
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
		projectContext, _ := project.FromContext(c.Request.Context())
		(&localMemberClient{p: p}).ServeArtifact(c.Request.Context(), memberclient.AuthContext{Role: projectContext.Role}, project.LocalRef(projectContext.ID), c.Writer, c.Request, c.Param("id"), step, rest)
	})
	projectAPI.GET("/events", p.projectEvents)
	handlers := p.registerMemberProjectRoutes(projectAPI)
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

// registerMemberProjectRoutes registers the Member-owned JSON API domains
// (credentials, alerts, schedules, serving, notebooks and their executions
// and MCP endpoint, viewers, MLflow, templates) on the Member project
// router. Uploads are registered beside them (registerUploadRoutes): the
// Home relays upload paths over the project HTTP stream rather than the
// buffered relay, because their payloads are unbounded blobs.
func (p *App) registerMemberProjectRoutes(projectAPI *gin.RouterGroup) memberProjectHandlers {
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
	// docs/design/jupyter-mcp-execution.md Phase 2 — read-only MCP endpoint
	// (§8). The Home checks the Origin/Host policy at its edge before
	// relaying; this handler keeps protocol and session handling. nil
	// unless cfg.MCP.Enabled (piper.go's New only constructs it then).
	if p.notebookMCP != nil {
		p.notebookMCP.RegisterRoutes(projectAPI)
	}

	viewerHandler := viewer.NewHandler(p.viewers, p.repos.Viewer)
	viewerHandler.RegisterRoutes(projectAPI)

	mlflow.NewHandler(mlflow.HandlerDeps{
		Repo:              p.repos.Mlflow,
		Outbox:            p.repos.Outbox,
		Clients:           p.mlflowClients,
		Credentials:       p.credentials,
		Runs:              p.repos.Run,
		DispatcherEnabled: p.cfg.Integrations.Mlflow.Enabled,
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
		StartRun: func(ctx context.Context, templateVersionID string, params map[string]any) (string, error) {
			return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{TemplateVersionID: templateVersionID, Params: params})
		},
		StartSweep: func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error) {
			projectContext, _ := project.FromContext(ctx)
			resp, err := p.runs.StartSweep(ctx, projectContext.ID, runlifecycle.SweepRequest{TemplateVersionID: templateVersionID, Experiment: experiment, Trials: trials})
			return resp.RunIDs, err
		},
		NextTime: runlifecycle.NextScheduleTime,
		GenID:    runlifecycle.GenScheduleID,
	}).RegisterRoutes(projectAPI)

	return memberProjectHandlers{serving: servingHandler, notebook: notebookHandler, viewer: viewerHandler}
}
