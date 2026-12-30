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
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func TestAskingForRuns(t *testing.T) {
	d := newDeps(t)
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	var canceled []string
	d.Cancel = func(_ context.Context, _, id string) error { canceled = append(canceled, id); return nil }
	startErr := error(nil)
	d.Requests = runrequest.NewService(context.Background(), runrequest.Deps{
		Repo: repos.RunRequest, Templates: d.Templates,
		Policy: func(context.Context, string) (string, error) { return execution.PolicyApprovalRequired, nil },
		Check:  func(context.Context, string, runrequest.Start) error { return startErr },
	})
	as := func(role security.ProjectRole, tool, args string) (string, error) {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		r = r.WithContext(project.WithContext(r.Context(), project.Context{ID: "a", Role: role}))
		result, err := d.Tools(r, "claude")[tool].Handler(r.Context(), json.RawMessage(args))
		if err != nil {
			return "", err
		}
		return string(result.StructuredContent), nil
	}

	const ask = `{"template_version_id":"t1","runs":[{"params":{"lr":1}}]}`
	for tool, args := range map[string]string{"piper_start_runs": ask, "piper_cancel_run": `{"id":"r1"}`, "piper_cancel_run_request": `{"id":"x"}`} {
		if _, err := as(security.ProjectRoleViewer, tool, args); err == nil || !strings.Contains(err.Error(), "member role") {
			t.Errorf("%s as viewer = %v", tool, err)
		}
	}
	out, err := as(security.ProjectRoleMember, "piper_start_runs", ask)
	if err != nil || !strings.Contains(out, `"awaiting_approval"`) || !strings.Contains(out, `"claude"`) {
		t.Fatalf("start = %s, %v", out, err)
	}
	var asked runrequest.Response
	if err := json.Unmarshal([]byte(out), &asked); err != nil {
		t.Fatal(err)
	}
	if out, err := as(security.ProjectRoleViewer, "piper_get_run_request", `{"id":"`+asked.ID+`"}`); err != nil || !strings.Contains(out, asked.ID) {
		t.Errorf("get = %s, %v", out, err)
	}
	// YAML is no argument, and a server fault keeps its cause to the log.
	if _, err := as(security.ProjectRoleMember, "piper_start_runs", `{"yaml":"x","template_version_id":"t1","runs":[{}]}`); err == nil {
		t.Error("a yaml argument was taken")
	}
	startErr = errors.New("dial db.internal")
	if _, err := as(security.ProjectRoleMember, "piper_start_runs", ask); err == nil || strings.Contains(err.Error(), "db.internal") {
		t.Errorf("server fault = %v", err)
	}

	// A run that ended answers its status; another project's is not found.
	if out, err := as(security.ProjectRoleMember, "piper_cancel_run", `{"id":"r1"}`); err != nil || !strings.Contains(out, run.StatusSuccess) || len(canceled) != 0 {
		t.Errorf("cancel an ended run = %s, %v, %v", out, err, canceled)
	}
	if _, err := as(security.ProjectRoleMember, "piper_cancel_run", `{"id":"theirs"}`); err == nil {
		t.Error("canceled another project's run")
	}
}
