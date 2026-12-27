package execplane

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
)

// The log a runtime keeps of a service or a notebook server is what its log
// routes answer, in its own project only, until it is deleted.
func TestServiceAndNotebookLogRoutes(t *testing.T) {
	outputDir, notebooksRoot := t.TempDir(), t.TempDir()
	p := newTestPiper(t, Config{OutputDir: outputDir, Notebook: NotebookRuntimeConfig{NotebooksRoot: notebooksRoot}})
	ctx := context.Background()
	const other = "other"
	if err := p.CreateProject(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.Serving.Upsert(ctx, &serving.Service{ProjectID: project.DefaultID, Name: "demo", Status: serving.StatusFailed}); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: project.DefaultID, Name: "demo", Status: notebook.StatusStopped, Token: "tok-1234567890"}); err != nil {
		t.Fatal(err)
	}
	runtimeName := project.DefaultID + "__demo"
	hash := sha256.Sum256([]byte(runtimeName))
	files := map[string]string{
		filepath.Join(servingProcessDir(outputDir), runtimeName+".log"):                       "from the service\n",
		filepath.Join(notebooksRoot, ".piper", "processes", fmt.Sprintf("%x.log", hash[:16])): "from the notebook tok-1234567890\n",
	}
	for file, text := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	router := p.Handler(nil)
	do := func(method, projectID, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/api/projects/"+projectID+path, nil))
		return rec
	}
	for path, want := range map[string]string{"/services/demo": "from the service", "/notebooks/demo": "from the notebook [REDACTED]"} {
		if rec := do(http.MethodGet, project.DefaultID, path+"/logs"); rec.Code != http.StatusOK || rec.Body.String() != want+"\n" {
			t.Errorf("GET %s/logs = %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
		rec := do(http.MethodGet, project.DefaultID, path+"/logs/stream")
		if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Count(body, want) != 1 || !strings.Contains(body, "event: done\n") {
			t.Errorf("GET %s/logs/stream = %d %s, want %q once and done", path, rec.Code, body, want)
		}
		for _, suffix := range []string{"/logs", "/logs/stream"} {
			if rec := do(http.MethodGet, other, path+suffix); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s in another project = %d %s, want 404", path+suffix, rec.Code, rec.Body.String())
			}
			missing := strings.Replace(path, "demo", "missing", 1) + suffix
			if rec := do(http.MethodGet, project.DefaultID, missing); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d %s, want 404", missing, rec.Code, rec.Body.String())
			}
		}
		if rec := do(http.MethodDelete, project.DefaultID, path); rec.Code != http.StatusNoContent {
			t.Errorf("DELETE %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for file := range files {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("%s is left after the delete: %v", file, err)
		}
	}
}
