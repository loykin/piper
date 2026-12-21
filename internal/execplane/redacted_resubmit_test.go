package execplane

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
)

// TestRedactedYAMLIsRefusedOnSubmit resubmits the YAML a response returned
// (redacted by its constructor) to every create path that takes a
// manifest. Each must answer 400 with manifest.ErrRedactedCopy instead of
// storing the placeholders in place of the user's values.
func TestRedactedYAMLIsRefusedOnSubmit(t *testing.T) {
	const projectID = "redacted-resubmit"
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := p.seedProject(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	router := p.Handler(nil)

	const pipelineYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: redacted
spec:
  steps:
    - name: s
      run:
        command: [echo, "password: hunter2"]
`
	const notebookYAML = `apiVersion: piper/v1
kind: Notebook
metadata:
  name: redacted-nb
  annotations:
    note: "token: abc123"
spec:
  driver:
    placement:
      runtime: baremetal
`
	const serviceYAML = `apiVersion: piper/v1
kind: ModelService
metadata:
  name: redacted-svc
spec:
  model:
    from_upload: AKIAIOSFODNN7EXAMPLE
  run:
    command: [python3, serve.py]
    port: 8080
`
	cases := []struct {
		path string
		body map[string]any
	}{
		{"/pipeline-templates", map[string]any{"yaml": template.NewTemplateResponse(&template.Template{YAML: pipelineYAML}).YAML}},
		{"/runs", map[string]any{"yaml": run.NewRunResponse(&run.Run{PipelineYAML: pipelineYAML}).PipelineYAML}},
		{"/schedules", map[string]any{"name": "redacted", "type": "immediate",
			"yaml": schedule.NewScheduleResponse(&schedule.Schedule{PipelineYAML: pipelineYAML}).PipelineYAML}},
		{"/notebooks", map[string]any{"yaml": notebook.NewNotebookServerResponse(&notebook.NotebookServer{YAML: notebookYAML}).YAML}},
		{"/services", map[string]any{"yaml": serving.NewServiceResponse(&serving.Service{YAML: serviceYAML}).YAML}},
	}
	for _, tc := range cases {
		yaml, _ := tc.body["yaml"].(string)
		if !strings.Contains(yaml, "[REDACTED") {
			t.Fatalf("%s: the response YAML is not redacted, the case tests nothing: %q", tc.path, yaml)
		}
		raw, _ := json.Marshal(tc.body)
		req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+tc.path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), manifest.ErrRedactedCopy.Error()) {
			t.Errorf("POST %s with a redacted copy: status %d, body %s; want 400 naming the redacted copy", tc.path, rec.Code, rec.Body)
		}
	}
}
