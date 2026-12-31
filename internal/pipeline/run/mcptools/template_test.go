package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
)

func TestAnAgentSavesATemplateAsANewVersion(t *testing.T) {
	d := newDeps(t)
	runtimeErr := error(nil)
	d.SaveTemplate = template.NewService(template.ServiceDeps{
		Templates: d.Templates, Parse: pipeline.Parse,
		ValidatePipeline: func(*pipeline.Pipeline) error { return runtimeErr },
	}).Submit
	save := func(role security.ProjectRole, yaml string) (template.TemplateResponse, error) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		ctx := project.WithContext(r.Context(), project.Context{ID: "a", Role: role})
		r = r.WithContext(security.WithIdentity(ctx, &security.Identity{ID: "ada"}))
		raw, _ := json.Marshal(map[string]string{"yaml": yaml})
		result, err := d.Tools(r, "claude")["piper_save_pipeline_template"].Handler(r.Context(), raw)
		if err != nil {
			return template.TemplateResponse{}, err
		}
		var saved template.TemplateResponse
		if err := json.Unmarshal(result.StructuredContent, &saved); err != nil {
			t.Fatal(err)
		}
		return saved, nil
	}
	versions := func() int {
		page, err := d.Templates.List(context.Background(), "a", template.Filter{Name: "fit"})
		if err != nil {
			t.Fatal(err)
		}
		return page.Total
	}

	written := func(version string) string {
		return strings.Replace(pipelineYAML, "{name: fit}", "{name: fit, version: "+version+"}", 1)
	}
	for name, tc := range map[string]struct {
		role       security.ProjectRole
		yaml, want string
	}{
		"viewer":           {security.ProjectRoleViewer, pipelineYAML, "member role"},
		"empty":            {security.ProjectRoleMember, " ", "yaml is required"},
		"unknown field":    {security.ProjectRoleMember, strings.Replace(pipelineYAML, "params:", "parms:", 1), "parms"},
		"existing version": {security.ProjectRoleMember, written("1"), "already exists"},
		"no volume":        {security.ProjectRoleMember, strings.Replace(pipelineYAML, "{command: [echo]}", "{path: a.py, command: [python3, a.py]}", 1), "volume_id is required"},
	} {
		if _, err := save(tc.role, tc.yaml); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s = %v, want %q", name, err, tc.want)
		}
	}
	runtimeErr = errors.New("this runtime needs an image")
	if _, err := save(security.ProjectRoleMember, pipelineYAML); err == nil || !strings.Contains(err.Error(), "needs an image") {
		t.Errorf("a pipeline the runtime refuses = %v", err)
	}
	runtimeErr = nil
	if n := versions(); n != 1 {
		t.Fatalf("%d versions after refusals, want 1", n)
	}

	changed := strings.Replace(pipelineYAML, "[echo]", "[date]", 1)
	saved, err := save(security.ProjectRoleMember, changed)
	if err != nil || saved.Version != 2 || saved.YAML != "" {
		t.Fatalf("save = %+v, %v; want version 2 without its YAML", saved, err)
	}
	stored, err := d.Templates.Get(context.Background(), "a", saved.ID)
	if err != nil || stored.YAML != changed || stored.CreatedBy != "ada" || stored.ClientID != "claude" {
		t.Errorf("stored = %+v, %v", stored, err)
	}
	if first, err := d.Templates.Get(context.Background(), "a", "t1"); err != nil || first.YAML != pipelineYAML || first.ClientID != "" {
		t.Errorf("version 1 = %+v, %v; want it as it was", first, err)
	}
}

func TestStartNamesTheParametersNothingChecked(t *testing.T) {
	d := newDeps(t)
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	d.Requests = runrequest.NewService(context.Background(), runrequest.Deps{
		Repo: repos.RunRequest, Templates: d.Templates,
		Policy: func(context.Context, string) (string, error) { return execution.PolicyApprovalRequired, nil },
		Check:  func(context.Context, string, runrequest.Start) error { return nil },
	})
	start := func(runs string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		r = r.WithContext(project.WithContext(r.Context(), project.Context{ID: "a", Role: security.ProjectRoleMember}))
		result, err := d.Tools(r, "claude")["piper_start_runs"].Handler(r.Context(), json.RawMessage(`{"template_version_id":"t1","experiment":"e","runs":`+runs+`}`))
		if err != nil {
			t.Fatal(err)
		}
		return string(result.StructuredContent)
	}
	if out := start(`[{"params":{"lr":1,"learning_rate":1}},{"params":{"depth":2}}]`); !strings.Contains(out, `"unchecked_params":["depth","learning_rate"]`) || !strings.Contains(out, `"awaiting_approval"`) {
		t.Errorf("start = %s", out)
	}
	if out := start(`[{"params":{"lr":1}}]`); strings.Contains(out, "unchecked_params") {
		t.Errorf("start with known names = %s", out)
	}
}
