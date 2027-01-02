package execplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/controlplane"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

const (
	boundaryProjectA = "boundary-a"
	boundaryProjectB = "boundary-b"
)

// Requests that pass the route's own input validation, so the walk
// reaches the project lookup instead of a 400 that says nothing about it.
// Keyed by "<method> <route path>"; the default is an empty JSON object.
var boundaryRequests = map[string]struct{ query, body string }{
	"GET /api/projects/:project_id/notebooks/:name/documents": {query: "?path=nb.ipynb"},
	"PUT /api/projects/:project_id/notebooks/:name/documents": {query: "?path=nb.ipynb", body: `{"content":{"cells":[],"metadata":{},"nbformat":4,"nbformat_minor":5}}`},
	"POST /api/projects/:project_id/credentials/:name/rotate": {body: `{"data":{"token":"x"}}`},
	"PATCH /api/projects/:project_id/schedules/:id":           {body: `{"enabled":true}`},
	"PATCH /api/projects/:project_id/members/:user_id":        {body: `{"role":"viewer"}`},
}

// seedBoundaryProject creates one of each project-owned resource in
// projectID on app's execution plane and returns the value each route parameter takes for
// it, keyed by "<literal segment before the parameter>/<parameter>" (the
// parameter names alone, such as :id, are shared by many resources).
func seedBoundaryProject(t *testing.T, p *App, projectID string) map[string]string {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	ids := map[string]string{
		"alert-rules/:id":               "rule-a",
		"credentials/:name":             "cred-a",
		"mlflow-integrations/:id":       "mlflow-a",
		"notebook-executions/:id":       "exec-a",
		"notebook-volumes/:id":          "vol-a",
		"notebooks/:name":               "nb-a",
		"pipeline-templates/:id":        "tpl-a",
		"runs/:id":                      "run-a",
		"run-requests/:id":              "req-a",
		"experiment-charts/*experiment": "exp/a",
		"artifacts/:step":               "train",
		"artifacts/:artifact":           "model",
		"artifacts/*path":               "train/model/w.bin",
		"tables/*path":                  "train/model/w.csv",
		"steps/:step":                   "train",
		"schedules/:id":                 "sch-a",
		"services/:name":                "svc-a",
		"tensorboards/:name":            "tb-a",
		"uploads/:name":                 "up-a",
		"files/*path":                   "w.bin",
	}
	notify, _ := json.Marshal([]string{"ops"})
	tpl := &template.Template{ProjectID: projectID, ID: ids["pipeline-templates/:id"], Name: "p", Version: 1,
		YAML: "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: p\nspec:\n  steps:\n    - name: train\n      run:\n        command: [\"true\"]\n", Tags: []string{}}
	steps := []func() error{
		func() error { return p.CreateProject(ctx, projectID) },
		func() error {
			return p.repos.AlertRule.Create(ctx, &alerting.Rule{ID: ids["alert-rules/:id"], ProjectID: projectID, Name: "r", Source: alerting.SourceEvent,
				EventType: "run.completed", Notify: []string{"ops"}, NotifyJSON: string(notify), Enabled: true, CreatedAt: now, UpdatedAt: now})
		},
		func() error {
			return p.repos.Credential.Create(ctx, &credential.Metadata{ProjectID: projectID, Name: ids["credentials/:name"], Kind: credential.KindGeneric, Keys: []string{"token"}}, []byte("secret"))
		},
		func() error {
			return p.repos.Mlflow.CreateIntegration(ctx, &mlflow.MLflowIntegration{ID: ids["mlflow-integrations/:id"], ProjectID: projectID, Name: "m",
				TrackingURI: "https://mlflow.example.com", CredentialRef: ids["credentials/:name"], Enabled: true,
				ExperimentTemplate: mlflow.DefaultExperimentTemplate, ArtifactMode: string(mlflow.ArtifactModeReference)})
		},
		func() error {
			return p.repos.NotebookVolume.Create(ctx, &notebook.NotebookVolume{ProjectID: projectID, ID: ids["notebook-volumes/:id"], Label: "v", Status: notebook.VolumeStatusReleased, WorkDir: t.TempDir()})
		},
		func() error {
			return p.repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: ids["notebooks/:name"], Status: notebook.StatusStopped})
		},
		func() error {
			return p.repos.NotebookExecution.CreateExecution(ctx, &execution.NotebookExecution{ID: ids["notebook-executions/:id"], ProjectID: projectID,
				NotebookName: ids["notebooks/:name"], NotebookPath: "nb.ipynb", ResultPath: "r.ipynb", Kind: execution.KindNotebook,
				Status: execution.StatusAwaitingApproval, QueuedAt: now, UpdatedAt: now})
		},
		func() error { return p.repos.PipelineTemplate.Create(ctx, tpl) },
		func() error {
			return p.repos.RunRequest.Create(ctx, &runrequest.Request{ProjectID: projectID, ID: ids["run-requests/:id"], TemplateVersionID: tpl.ID,
				TemplateName: "p", RunsJSON: `[{"params":{}}]`, RunIDsJSON: "[]", Status: runrequest.StatusAwaitingApproval, CreatedAt: now, UpdatedAt: now})
		},
		func() error {
			_, err := p.repos.ExperimentChart.Save(ctx, "", &experimentchart.Board{ProjectID: projectID, Experiment: ids["experiment-charts/*experiment"], PageJSON: "[]", Revision: "r", UpdatedAt: now})
			return err
		},
		func() error {
			return p.repos.Run.Create(ctx, &run.Run{ID: ids["runs/:id"], ProjectID: projectID, PipelineName: "p", Status: run.StatusFailed,
				StartedAt: now, EndedAt: &now, PipelineYAML: tpl.YAML, ParamsJSON: "{}"})
		},
		func() error {
			return p.repos.Step.Upsert(ctx, &run.Step{ProjectID: projectID, RunID: ids["runs/:id"], StepName: ids["steps/:step"], Status: "failed"})
		},
		func() error {
			return p.repos.Schedule.Create(ctx, &schedule.Schedule{ProjectID: projectID, ID: ids["schedules/:id"], Name: "s", VersionID: tpl.ID,
				ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", NextRunAt: now, CreatedAt: now, UpdatedAt: now})
		},
		func() error {
			_, err := p.repos.Serving.Add(ctx, &serving.Service{ProjectID: projectID, Name: ids["services/:name"], Status: serving.StatusStopped})
			return err
		},
		func() error {
			return p.repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: projectID, Name: ids["tensorboards/:name"], Status: tensorboard.StatusStopped})
		},
		func() error {
			return p.store.Put(ctx, objectkey.Artifact(projectID, ids["runs/:id"], "train", "model")+"/w.bin", strings.NewReader("w"), -1)
		},
		func() error {
			return p.store.Put(ctx, objectkey.Upload(projectID, ids["uploads/:name"])+"w.bin", strings.NewReader("w"), -1)
		},
	}
	for i, step := range steps {
		if err := step(); err != nil {
			t.Fatalf("seed %s step %d: %v", projectID, i, err)
		}
	}
	return ids
}

// boundaryPath fills every parameter of route path with the seeded value
// for it. ok is false when a parameter has no seed.
func boundaryPath(path, projectID string, ids map[string]string) (string, string, bool) {
	parts := strings.Split(path, "/")
	literal := ""
	for i, seg := range parts {
		switch {
		case seg == ":project_id":
			parts[i] = projectID
		case strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*"):
			key := literal + "/" + seg
			value, ok := ids[key]
			if !ok {
				return "", key, false
			}
			parts[i] = value
		default:
			literal = seg
		}
	}
	return strings.Join(parts, "/"), "", true
}

// assertProjectBoundary walks every /api/projects/:project_id/* route a
// client can reach through the Home (its own and the Member router's it
// relays) with a second path parameter, fills it with project A's ids and
// requests it under project B through the Home. Each must answer 404: a
// resource of another project reads as missing
// (docs/design/project-isolation.md §3). The test runs with a project
// admin (bearer, a system admin's session; "" in trusted mode), so the role
// layer never answers first. A route whose parameter has no seed fails the
// test, so a new route is covered as soon as it is registered.
func assertProjectBoundary(t *testing.T, routes []gin.RouteInfo, engine *gin.Engine, ids map[string]string, bearer string) {
	t.Helper()
	checked := 0
	for _, route := range routes {
		if !strings.HasPrefix(route.Path, "/api/projects/:project_id/") {
			continue
		}
		if !strings.ContainsAny(strings.TrimPrefix(route.Path, "/api/projects/:project_id"), ":*") {
			continue
		}
		if route.Method == http.MethodPut && slices.Contains([]string{"/api/projects/:project_id/files/*path", "/api/projects/:project_id/experiment-charts/*experiment"}, route.Path) {
			// It names no resource: it creates project B's own
			// (TestFilesOfAnotherProjectAreUntouched, TestExperimentChartsOverHTTP).
			continue
		}
		path, missing, ok := boundaryPath(route.Path, boundaryProjectB, ids)
		if !ok {
			t.Errorf("%s %s: no seed for parameter %q; seed one in seedBoundaryProject", route.Method, route.Path, missing)
			continue
		}
		input, ok := boundaryRequests[route.Method+" "+route.Path]
		if !ok {
			input.body = "{}"
		}
		req := httptest.NewRequest(route.Method, path+input.query, strings.NewReader(input.body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		checked++
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s with project A's ids under project B answered %d, want 404: %s", route.Method, route.Path, rec.Code, rec.Body.String())
		}
	}
	if checked < 50 {
		t.Fatalf("only %d routes checked — the walk is not exercising the router", checked)
	}
}

// TestProjectBoundaryContract walks the boundary through the Home over
// both Member transports: the in-process one to the Local Member and the
// real gRPC tunnel to a remote Member. The owner answers 404 for project
// A's ids under project B, and the Home relays that answer unchanged. The
// in-process walk runs with built-in auth, so it also reaches the Home's
// own project routes (members, agent tokens).
func TestProjectBoundaryContract(t *testing.T) {
	t.Run("in-process Local Member", func(t *testing.T) {
		ctx := context.Background()
		var provider *auth.Provider
		factory := func(deps controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
			cfg, err := builtInAuthFactory(deps)
			provider, _ = cfg.Authorizer.(*auth.Provider)
			return cfg, err
		}
		p := newTestPiperWithAuth(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}}, controlplane.AuthConfig{Factory: factory})
		for _, id := range []string{boundaryProjectA, boundaryProjectB} {
			if err := p.seedProject(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		ids := seedBoundaryProject(t, p, boundaryProjectA)
		// The Home's own: a member of project A and that member's agent token.
		holder, err := provider.CreateUser(ctx, security.CreateUserInput{Username: "holder", Password: "password-holder"})
		if err != nil {
			t.Fatal(err)
		}
		if err := provider.AddMember(ctx, &security.ProjectMember{ProjectID: boundaryProjectA, UserID: holder.ID, Role: "member"}); err != nil {
			t.Fatal(err)
		}
		token, _, err := provider.CreateAgentToken(ctx, &security.Identity{ID: holder.ID}, boundaryProjectA, security.CreateAgentTokenInput{Name: "agent", Role: security.ProjectRoleViewer, ExpiresInDays: 1})
		if err != nil {
			t.Fatal(err)
		}
		ids["members/:user_id"] = holder.ID
		ids["agent-tokens/:token_id"] = token.ID
		if _, err := provider.CreateUser(ctx, security.CreateUserInput{Username: "root", Password: "password-root", SystemAdmin: true}); err != nil {
			t.Fatal(err)
		}
		login, err := provider.Login(ctx, "root", "password-root")
		if err != nil {
			t.Fatal(err)
		}
		engine := homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"}).(*gin.Engine)
		assertProjectBoundary(t, homeVisibleRoutes(p, engine), engine, ids, login.AccessToken)
	})
	t.Run("remote Member over the tunnel", func(t *testing.T) {
		const memberID = "member-1"
		home := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
		member := newTestMember(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
		ids := seedBoundaryProject(t, member, boundaryProjectA)
		if err := member.CreateProject(context.Background(), boundaryProjectB); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{boundaryProjectA, boundaryProjectB} {
			if err := homeOf(home).directory.Create(context.Background(), &project.Project{ID: id, Name: id, OwnerMemberID: memberID}); err != nil {
				t.Fatal(err)
			}
		}
		tunnel := startTunnelHome(t, map[string]string{memberID: "secret"})
		tunnel.enroll(t, member, memberID, "secret")
		engine := tunnel.homeRouter(t, home)
		assertProjectBoundary(t, homeVisibleRoutes(home, engine), engine, ids, "")
	})
}
