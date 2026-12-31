package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/security"
)

func TestStartNotebookServer(t *testing.T) {
	f := newTestFixture(t)
	f.notebooks.put(&notebook.NotebookServer{ProjectID: "proj-1", Name: "asleep", Status: notebook.StatusStopped, Token: tokenFixture, WorkDir: workdirFixture})
	var started []string
	h := NewHandler(Deps{Notebooks: f.notebooks, Executions: f.service, Start: func(ctx context.Context, projectID, name string) error {
		switch name {
		case "none":
			return fmt.Errorf("%w: notebook %q", notebook.ErrNotFound, name)
		case "broken":
			return errors.New("dial docker.internal refused")
		}
		started = append(started, projectID+"/"+name)
		f.notebooks.put(&notebook.NotebookServer{ProjectID: projectID, Name: name, Status: notebook.StatusStarting, Token: tokenFixture, WorkDir: workdirFixture})
		return nil
	}}, Config{SessionTTL: time.Minute})
	call := func(role security.ProjectRole, tool string, args map[string]any) (string, bool) {
		t.Helper()
		r := newTestRouter(h, role)
		sessionID, _ := mustInitialize(t, r, "proj-1")
		opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}
		result := callTool(t, r, opts, 2, tool, args)
		return result.Content[0].Text + string(result.StructuredContent), result.IsError
	}

	// The refusal of a stopped server names the way on.
	text, refused := call(security.ProjectRoleMember, "piper_list_notebook_files", map[string]any{"name": "asleep"})
	if !refused || !strings.Contains(text, "it is stopped") || !strings.Contains(text, "piper_start_notebook_server") {
		t.Errorf("files of a stopped server = %q", text)
	}
	if text, refused := call(security.ProjectRoleViewer, "piper_start_notebook_server", map[string]any{"name": "asleep"}); !refused || !strings.Contains(text, "member") {
		t.Errorf("start as viewer = %q", text)
	}
	if text, refused := call(security.ProjectRoleMember, "piper_start_notebook_server", map[string]any{"name": "none"}); !refused || !strings.Contains(text, "none") {
		t.Errorf("start of no server = %q", text)
	}
	if text, refused := call(security.ProjectRoleMember, "piper_start_notebook_server", map[string]any{"name": "broken"}); !refused || strings.Contains(text, "docker.internal") {
		t.Errorf("a fault = %q, want it without its cause", text)
	}
	text, refused = call(security.ProjectRoleMember, "piper_start_notebook_server", map[string]any{"name": "asleep"})
	if refused || !strings.Contains(text, `"status":"starting"`) || strings.Contains(text, tokenFixture) || strings.Contains(text, workdirFixture) {
		t.Errorf("start = %q", text)
	}

	if err := f.service.SetPolicy(context.Background(), execution.Actor{ID: "admin", Role: security.ProjectRoleAdmin}, "proj-1", execution.ExecutionPolicyChange{MCPPolicy: execution.PolicyDisabled}); err != nil {
		t.Fatal(err)
	}
	if text, refused := call(security.ProjectRoleMember, "piper_start_notebook_server", map[string]any{"name": "asleep"}); !refused || !strings.Contains(text, "disabled") {
		t.Errorf("start under disabled = %q", text)
	}
	if len(started) != 1 || started[0] != "proj-1/asleep" {
		t.Errorf("started = %v", started)
	}
}
