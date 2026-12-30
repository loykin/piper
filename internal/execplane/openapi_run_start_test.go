package execplane

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/template"
	"gopkg.in/yaml.v3"
)

// runStartOperation reports whether POST path starts exactly one run.
func runStartOperation(path string) bool {
	return path == "/api/projects/{project_id}/runs" ||
		strings.HasSuffix(path, "/rerun") ||
		strings.HasSuffix(path, "/pipeline-templates/{id}/run")
}

// TestRunStartOperationsAnswerRunCreated keeps one answer for "a run was
// started": every operation that starts one run answers 201 with
// RunCreated {run_id}, and no other response schema names a run by a lone
// id or run_id property. A start path with its own response shape cannot
// come back.
func TestRunStartOperationsAnswerRunCreated(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	type operation struct {
		Responses map[string]struct {
			Content map[string]struct {
				Schema map[string]any `yaml:"schema"`
			} `yaml:"content"`
		} `yaml:"responses"`
	}

	var starts []string
	for path, item := range spec.Paths {
		node, ok := item["post"]
		if !ok || !runStartOperation(path) {
			continue
		}
		starts = append(starts, path)
		var op operation
		if err := node.Decode(&op); err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		created, ok := op.Responses["201"]
		if !ok {
			t.Errorf("POST %s starts a run but has no 201 response", path)
			continue
		}
		body, ok := created.Content["application/json"]
		if name, isRef := refName(body.Schema); !ok || !isRef || name != "RunCreated" {
			t.Errorf("POST %s 201 must be $ref RunCreated, got %v", path, body.Schema)
		}
	}
	sort.Strings(starts)
	want := []string{
		"/api/projects/{project_id}/pipeline-templates/{id}/run",
		"/api/projects/{project_id}/runs",
		"/api/projects/{project_id}/runs/{id}/rerun",
	}
	if strings.Join(starts, "\n") != strings.Join(want, "\n") {
		t.Errorf("run-start operations = %v, want %v", starts, want)
	}

	schemas := loadOpenAPISchemas(t)
	for _, b := range openAPISchemaTypes {
		if b.use != responseSchema || b.schema == "RunCreated" {
			continue
		}
		props, _ := schemas[b.schema]["properties"].(map[string]any)
		if len(props) != 1 {
			continue
		}
		for name := range props {
			if name == "id" || name == "run_id" {
				t.Errorf("response schema %s carries only %q; a started run is answered with RunCreated", b.schema, name)
			}
		}
	}
}

// TestSweepLimitIsDocumented: the UI takes the limit from the spec's maxItems.
func TestSweepLimitIsDocumented(t *testing.T) {
	runs, _ := loadOpenAPISchemas(t)["SweepRequest"]["properties"].(map[string]any)["runs"].(map[string]any)
	if runs["maxItems"] != template.MaxSweepRuns {
		t.Errorf("SweepRequest.runs maxItems = %v, want template.MaxSweepRuns (%d)", runs["maxItems"], template.MaxSweepRuns)
	}
}
