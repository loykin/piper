package execplane

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
)

// What a runtime stores for a service or a notebook server is what its log
// routes answer, in its own project only and without the name it is stored
// under.
func TestServiceAndNotebookLogRoutes(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	ctx := context.Background()
	const other = "other"
	if err := p.CreateProject(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.Serving.Upsert(ctx, &serving.Service{ProjectID: project.DefaultID, Name: "demo", Status: serving.StatusFailed}); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: project.DefaultID, Name: "demo", Status: notebook.StatusStopped}); err != nil {
		t.Fatal(err)
	}
	for runID, text := range map[string]string{logsink.ServiceRunID("demo"): "from the service", logsink.NotebookRunID("demo"): "from the notebook"} {
		sink := logsink.NewBufferedLogSink(project.DefaultID, logStore{stats: p.stats})
		sink.Append(runID, logsink.RuntimeStep, logsink.StreamCombined, text, time.Now())
		sink.Stop()
	}

	router := p.Handler(nil)
	get := func(projectID, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+path, nil))
		return rec
	}
	for path, want := range map[string]string{"/services/demo/logs": "from the service", "/notebooks/demo/logs": "from the notebook"} {
		for _, suffix := range []string{"", "/stream"} {
			rec := get(project.DefaultID, path+suffix)
			body := rec.Body.String()
			if rec.Code != http.StatusOK || strings.Count(body, "from the ") != 1 || !strings.Contains(body, want) {
				t.Errorf("GET %s = %d %s, want only %q", path+suffix, rec.Code, body, want)
			}
			if strings.Contains(body, "svc:") || strings.Contains(body, "nb:") {
				t.Errorf("GET %s shows the log's stored name: %s", path+suffix, body)
			}
			if suffix != "" && !strings.Contains(body, "event: done\n") {
				t.Errorf("GET %s did not end: %s", path+suffix, body)
			}
			if rec := get(other, path+suffix); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s in another project = %d %s, want 404", path+suffix, rec.Code, rec.Body.String())
			}
			missing := strings.Replace(path, "demo", "missing", 1) + suffix
			if rec := get(project.DefaultID, missing); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d %s, want 404", missing, rec.Code, rec.Body.String())
			}
		}
	}
}
