package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
)

const pipelineYAML = `apiVersion: piper/v1
kind: Pipeline
metadata: {name: fit}
spec:
  metrics: [{name: acc, label: Accuracy, unit: percentunit, goal: highest}]
  steps:
    - name: train
      run: {command: [echo]}
      params: {lr: 0.1, epochs: 5}
`

// metrics answers one page per run ID; without any it fails.
type metrics struct {
	statsstore.MetricBackend
	points map[string][]statsstore.MetricPoint
}

func (m metrics) QueryMetrics(_ context.Context, q statsstore.MetricQuery) (statsstore.MetricPage, error) {
	if m.points == nil {
		return statsstore.MetricPage{}, errors.New("http://stats.internal refused")
	}
	return statsstore.MetricPage{Points: m.points[q.RunID]}, nil
}

type hooks struct{ run.RunHooks }

func (hooks) BeforeListRuns(context.Context, *http.Request) (run.RunFilter, error) {
	return run.RunFilter{PipelineName: "other"}, nil
}
func (hooks) BeforeGetRun(context.Context, *http.Request, string) error {
	return errors.New("not yours")
}

func newDeps(t *testing.T) Deps {
	t.Helper()
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"a", "b"} {
		must(repos.Project.Create(ctx, id))
	}
	now := time.Now().UTC().Truncate(time.Second)
	must(repos.PipelineTemplate.Create(ctx, &template.Template{ID: "t1", ProjectID: "a", Name: "fit", Version: 1, YAML: pipelineYAML, CreatedAt: now, UpdatedAt: now}))
	for i, r := range []run.Run{
		{ID: "r1", ProjectID: "a", Name: "default", ParamsJSON: "{}"},
		{ID: "r2", ProjectID: "a", ParamsJSON: `{"lr":0.5}`},
		{ID: "theirs", ProjectID: "b", ParamsJSON: "{}"},
	} {
		r.Experiment, r.PipelineName, r.Status, r.PipelineYAML = "exp", "fit", run.StatusSuccess, pipelineYAML
		r.StartedAt = now.Add(time.Duration(i) * time.Minute)
		must(repos.Run.Create(ctx, &r))
	}
	must(repos.Step.Upsert(ctx, &run.Step{ProjectID: "a", RunID: "r2", StepName: "train", Status: run.StepPending, Error: "boom"}))
	return Deps{Runs: repos.Run, Steps: repos.Step, Templates: repos.PipelineTemplate, Charts: experimentchart.NewService(repos.ExperimentChart), Metrics: metrics{points: map[string][]statsstore.MetricPoint{
		"r2": {{ID: 1, StepName: "train", Key: "acc", Value: 0.5}, {ID: 2, StepName: "train", Key: "acc", Value: 0.9}},
	}}}
}

// call answers the tool's structured result, or its error.
func call(t *testing.T, d Deps, projectID, tool, args string) (string, error) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	r = r.WithContext(project.WithContext(r.Context(), project.Context{ID: projectID}))
	result, err := d.Tools(r, "client")[tool].Handler(r.Context(), json.RawMessage(args))
	if err != nil {
		return "", err
	}
	return string(result.StructuredContent), nil
}

func TestReadsCompareAnExperiment(t *testing.T) {
	d := newDeps(t)
	for _, tc := range []struct {
		tool, args string
		want, not  []string
	}{
		{"piper_list_pipeline_templates", ``, []string{`"id":"t1"`, `"total":1`}, []string{"apiVersion"}},
		{"piper_get_pipeline_template", `{"id":"t1"}`, []string{"epochs: 5"}, nil},
		{"piper_list_experiments", `{"name":"ex"}`, []string{`"name":"exp"`, `"runs":2`, `"success":2`}, nil},
		{"piper_list_runs", `{"experiment":"exp"}`, []string{`"id":"r2"`, `"params":{"lr":0.5}`, `"train/acc":0.9`, `"name":"default"`, `"total":2`, `"metric_definitions":[{"name":"acc","label":"Accuracy","unit":"percentunit","goal":"highest"}]`}, []string{"theirs", "apiVersion"}},
		{"piper_list_runs", `{"limit":1,"offset":1}`, []string{`"id":"r1"`, `"metrics":{}`, `"total":2`}, []string{`"id":"r2"`}},
		{"piper_list_runs", `{"status":"failed"}`, []string{`"runs":[]`, `"total":0`, `"metric_definitions":[]`}, nil},
		{"piper_get_run", `{"id":"r2"}`, []string{`"defaults":{"epochs":5,"lr":0.1}`, `"effective":{"epochs":5,"lr":0.5}`, `"error":"boom"`, `"train/acc":0.9`, `"label":"Accuracy"`}, nil},
	} {
		got, err := call(t, d, "a", tc.tool, tc.args)
		if err != nil {
			t.Errorf("%s %s: %v", tc.tool, tc.args, err)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s %s lacks %s: %s", tc.tool, tc.args, want, got)
			}
		}
		for _, not := range tc.not {
			if strings.Contains(got, not) {
				t.Errorf("%s %s has %s: %s", tc.tool, tc.args, not, got)
			}
		}
	}
}

func TestReadsRefuse(t *testing.T) {
	d := newDeps(t)
	for _, tc := range []struct{ project, tool, args, want string }{
		{"b", "piper_get_run", `{"id":"r2"}`, `run "r2" not found`},
		{"b", "piper_get_pipeline_template", `{"id":"t1"}`, `"t1" not found`},
		{"a", "piper_get_run", `{}`, "id is required"},
		{"a", "piper_list_runs", `{"limit":101}`, "between 1 and 100"},
		{"a", "piper_list_runs", `{"offset":-1}`, "negative"},
		{"a", "piper_list_runs", `{"experimnt":"exp"}`, "unknown field"},
	} {
		if got, err := call(t, d, tc.project, tc.tool, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s in %s = %s, %v; want %q", tc.tool, tc.args, tc.project, got, err, tc.want)
		}
	}
	// A store that fails is not a run without metrics, and its address stays in the log.
	d.Metrics = metrics{}
	if _, err := call(t, d, "a", "piper_list_runs", ``); err == nil || strings.Contains(err.Error(), "stats.internal") {
		t.Errorf("metrics of a failing store = %v", err)
	}
}

// The hooks that guard GET /runs guard the tools.
func TestReadsKeepTheServersHooks(t *testing.T) {
	d := newDeps(t)
	d.Hooks = hooks{}
	for _, args := range []string{``, `{"pipeline_name":"fit"}`} {
		if got, err := call(t, d, "a", "piper_list_runs", args); err != nil || !strings.Contains(got, `"runs":[]`) {
			t.Errorf("list %s = %s, %v; want none", args, got, err)
		}
	}
	if got, err := call(t, d, "a", "piper_list_experiments", ``); err != nil || !strings.Contains(got, `"experiments":[]`) {
		t.Errorf("experiments = %s, %v; want none", got, err)
	}
	if got, err := call(t, d, "a", "piper_get_run", `{"id":"r1"}`); err == nil || err.Error() != "not yours" {
		t.Errorf("get = %s, %v; want the hook's refusal", got, err)
	}
}

func TestAgentsArrangeCharts(t *testing.T) {
	d := newDeps(t)
	as := func(role security.ProjectRole, projectID, tool, args string) (string, error) {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		ctx := security.WithIdentity(r.Context(), &security.Identity{ID: "dana"})
		r = r.WithContext(project.WithContext(ctx, project.Context{ID: projectID, Role: role}))
		result, err := d.Tools(r, "client")[tool].Handler(r.Context(), json.RawMessage(args))
		if err != nil {
			return "", err
		}
		return string(result.StructuredContent), nil
	}
	const get, save = "piper_get_experiment_charts", "piper_save_experiment_charts"
	const chart = `{"id":"1","type":"stacked","y":["metric:train/a","metric:train/b"],"layout":{"x":0,"y":0,"w":6,"h":11}}`
	if got, err := as(security.ProjectRoleViewer, "a", get, `{"experiment":"exp"}`); err != nil || !strings.Contains(got, `"arranged":false`) {
		t.Fatalf("none = %s, %v", got, err)
	}
	if _, err := as(security.ProjectRoleViewer, "a", save, `{"experiment":"exp","charts":[]}`); err == nil || !strings.Contains(err.Error(), "member role") {
		t.Errorf("a viewer saves = %v", err)
	}
	if _, err := as(security.ProjectRoleMember, "a", save, `{"experiment":"exp","charts":[`+chart+`]}`); err != nil {
		t.Fatal(err)
	}
	got, err := as(security.ProjectRoleViewer, "a", get, `{"experiment":"exp"}`)
	if err != nil || !strings.Contains(got, `"arranged":true`) || !strings.Contains(got, `"y":["metric:train/a","metric:train/b"]`) || !strings.Contains(got, `"updated_by":"dana"`) {
		t.Errorf("saved = %s, %v", got, err)
	}
	var page experimentchart.Response
	if err := json.Unmarshal([]byte(got), &page); err != nil {
		t.Fatal(err)
	}
	if got, err := as(security.ProjectRoleMember, "a", save, `{"experiment":"exp","description":"why","revision":"`+page.Revision+`"}`); err != nil || !strings.Contains(got, `"description":"why"`) || !strings.Contains(got, "metric:train/a") {
		t.Errorf("a description takes the charts away = %s, %v", got, err)
	}
	if _, err := as(security.ProjectRoleMember, "a", save, `{"experiment":"told","description":"why"}`); err != nil {
		t.Error(err)
	}
	if got, err := as(security.ProjectRoleViewer, "a", get, `{"experiment":"told"}`); err != nil || !strings.Contains(got, `"arranged":false`) || !strings.Contains(got, `"description":"why"`) {
		t.Errorf("only a description = %s, %v", got, err)
	}
	if got, err := as(security.ProjectRoleViewer, "b", get, `{"experiment":"exp"}`); err != nil || !strings.Contains(got, `"arranged":false`) {
		t.Errorf("another project = %s, %v", got, err)
	}
	for args, want := range map[string]string{
		`{"experiment":"exp","charts":[]}`: "somebody else changed",
		`{"experiment":"exp"}`:             "charts or description is required",
		`{"charts":[]}`:                    "experiment is required",
		`{"experiment":"new","charts":[` + chart + `,` + chart + `]}`:            "used twice",
		`{"experiment":"new","charts":[{"id":"1","type":"bars","color":"red"}]}`: "unknown field",
	} {
		if _, err := as(security.ProjectRoleMember, "a", save, args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v; want %q", args, err, want)
		}
	}
}
