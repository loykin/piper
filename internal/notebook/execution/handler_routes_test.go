package execution

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// Executions are addressed by id alone: the detail and action routes resolve
// the owning notebook themselves instead of requiring it in the path.
func TestExecutionRoutesAreAddressedByID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newHarness(t, PolicyApprovalRequired)
	h.seedNotebook("nb.ipynb", 1)
	exec, _, err := h.svc.CreateExecution(context.Background(), adminActor, testProject, testNotebook, CreateExecutionRequest{Kind: KindNotebook, Path: "nb.ipynb"}, "")
	if err != nil {
		t.Fatalf("CreateExecution: %v", err)
	}

	router := gin.New()
	NewHandler(h.svc).RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: testProject, Role: security.ProjectRoleAdmin})
		ctx = security.WithIdentity(ctx, &security.Identity{ID: adminActor.ID})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))
	send := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/projects/"+testProject+path, nil))
		return rec
	}
	do := func(method, path string) int { return send(method, path).Code }

	if code := do(http.MethodGet, "/notebook-executions/"+exec.ID); code != http.StatusOK {
		t.Fatalf("GET detail = %d, want 200", code)
	}
	if code := do(http.MethodGet, "/notebook-executions/missing"); code != http.StatusNotFound {
		t.Fatalf("GET unknown id = %d, want 404", code)
	}
	if code := do(http.MethodGet, "/notebook-executions/"+exec.ID+"/code"); code != http.StatusOK {
		t.Fatalf("GET code = %d, want 200", code)
	}
	if code := do(http.MethodGet, "/notebook-executions/missing/code"); code != http.StatusNotFound {
		t.Fatalf("GET code of unknown id = %d, want 404", code)
	}
	h.seedNotebook("nb.ipynb", 2)
	if code := do(http.MethodGet, "/notebook-executions/"+exec.ID+"/code"); code != http.StatusConflict {
		t.Fatalf("GET code that changed = %d, want 409", code)
	}
	if err := h.notebooks.SetStatus(context.Background(), testProject, testNotebook, notebook.StatusStopped, ""); err != nil {
		t.Fatal(err)
	}
	if code := do(http.MethodGet, "/notebook-executions/"+exec.ID+"/code"); code != http.StatusServiceUnavailable {
		t.Fatalf("GET code of a stopped notebook = %d, want 503", code)
	}
	if code := do(http.MethodPost, "/notebook-executions/"+exec.ID+"/deny"); code != http.StatusNoContent {
		t.Fatalf("POST deny = %d, want 204", code)
	}
	got, err := h.svc.GetExecution(context.Background(), testProject, exec.ID)
	if err != nil || got.Status == StatusAwaitingApproval || len(executionTransitions[got.Status]) != 0 {
		t.Fatalf("status after deny = %v (err %v), want a terminal status", got, err)
	}
	if code := do(http.MethodGet, "/notebook-executions/"+exec.ID+"/code"); code != http.StatusConflict {
		t.Fatalf("GET code after the decision = %d, want 409", code)
	}
	// Too late: the answer says so.
	for action, want := range map[string]string{
		"approve": "this execution is no longer waiting for approval (it is cancelled)",
		"deny":    "this execution is no longer waiting for approval (it is cancelled)",
		"cancel":  "this execution has already ended (cancelled); there is nothing to cancel",
	} {
		rec := send(http.MethodPost, "/notebook-executions/"+exec.ID+"/"+action)
		var answer httpx.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusConflict || answer.Code != ErrCodeStatusConflict || answer.Error != want {
			t.Errorf("%s of an ended execution = %d %+v", action, rec.Code, answer)
		}
	}
}
