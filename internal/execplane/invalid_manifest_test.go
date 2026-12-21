package execplane

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestInvalidPipelineYAMLIsBadRequest submits a pipeline the manifest gate
// refuses (an unknown field) to each path that takes a raw pipeline YAML.
// Each answers 400 naming the field: the caller's input is wrong, not the
// server (POST /runs marks it pipeline.InvalidRunInput; schedule create
// always parses).
func TestInvalidPipelineYAMLIsBadRequest(t *testing.T) {
	const projectID = "invalid-manifest"
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := p.seedProject(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	router := p.Handler(nil)

	const pipelineYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: invalid
spec:
  bogus: true
  steps:
    - name: s
      run:
        command: [echo, hi]
`
	cases := []struct {
		path string
		body map[string]any
	}{
		{"/runs", map[string]any{"yaml": pipelineYAML}},
		{"/schedules", map[string]any{"name": "invalid", "type": "immediate", "yaml": pipelineYAML}},
	}
	for _, tc := range cases {
		raw, _ := json.Marshal(tc.body)
		req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+tc.path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "bogus") {
			t.Errorf("POST %s with an unknown field: status %d, body %s; want 400 naming the field", tc.path, rec.Code, rec.Body)
		}
	}
}
