//go:build e2e

package execplane

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/template"
)

// e2ePost posts body as JSON and returns the status and response body.
func e2ePost(t *testing.T, url string, body any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, payload
}

// TestE2E_TemplateRunFetchesSnapshot covers step sources by reference
// (docs/design/project-isolation.md §2.2) end to end on baremetal:
//   - a raw-YAML run with source: local answers 400;
//   - a template run records template_version_id, and its step runs the
//     script and reads the file from the version's snapshot;
//   - deleting a version a schedule references answers 409 naming it;
//   - once the version is deleted, Rerun answers the named error.
func TestE2E_TemplateRunFetchesSnapshot(t *testing.T) {
	p, srv := newE2EServer(t)
	ctx := context.Background()
	api := srv.URL + e2eBase()

	pipelineYAML := `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: snap
  version: 1
spec:
  steps:
    - name: train
      run:
        path: run.sh
        deps: [data.txt]
        command: ["sh", "-c", "sh \"$PIPER_SCRIPT_PATH\" && cat data.txt"]
`
	if code, body := e2ePost(t, api+"/runs", map[string]any{"yaml": pipelineYAML}); code != http.StatusBadRequest ||
		!strings.Contains(string(body), "run uses source: local; run it from a pipeline template version") {
		t.Fatalf("raw local run: status = %d, body = %s; want 400", code, body)
	}

	// The version and its snapshot as template submit leaves them.
	version := &template.Template{ProjectID: e2eProjectID, Name: "snap", Version: 1, YAML: pipelineYAML, Tags: []string{}, CreatedAt: time.Now().UTC()}
	if err := p.repos.PipelineTemplate.Create(ctx, version); err != nil {
		t.Fatal(err)
	}
	for rel, content := range map[string]string{"run.sh": "echo from-snapshot\n", "data.txt": "snapshot-data\n"} {
		if err := p.store.Put(ctx, objectkey.Snapshot(e2eProjectID, version.ID)+rel, strings.NewReader(content), int64(len(content))); err != nil {
			t.Fatal(err)
		}
	}

	code, body := e2ePost(t, api+"/pipeline-templates/"+version.ID+"/run", map[string]any{})
	if code != http.StatusCreated {
		t.Fatalf("template run: status = %d, body = %s", code, body)
	}
	var started struct {
		RunID string `json:"run_id"`
	}
	_ = json.Unmarshal(body, &started)
	waitRunStatus(t, srv.URL, started.RunID, "success", 30*time.Second)

	r, err := p.repos.Run.Get(ctx, e2eProjectID, started.RunID)
	if err != nil || r == nil || r.TemplateVersionID != version.ID {
		t.Fatalf("run = %+v, %v; want template_version_id %q", r, err, version.ID)
	}
	resp, err := http.Get(api + "/runs/" + started.RunID + "/steps/train/logs")
	if err != nil {
		t.Fatal(err)
	}
	logs, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(logs, []byte("from-snapshot")) || !bytes.Contains(logs, []byte("snapshot-data")) {
		t.Fatalf("step logs do not show the snapshot files: %s", logs)
	}

	if code, body := e2ePost(t, api+"/pipeline-templates/"+version.ID+"/deploy", map[string]any{"cron": "0 2 * * *", "enabled": false}); code != http.StatusCreated {
		t.Fatalf("deploy: status = %d, body = %s", code, body)
	}
	del := func() (int, string) {
		req, _ := http.NewRequest(http.MethodDelete, api+"/pipeline-templates/"+version.ID, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := del(); code != http.StatusConflict || !strings.Contains(body, `schedule \"snap\"`) {
		t.Fatalf("delete referenced version: status = %d, body = %s; want 409 naming the schedule", code, body)
	}
	schedules, err := p.repos.Schedule.List(ctx, e2eProjectID, listing.Query{})
	if err != nil || len(schedules.Items) != 1 {
		t.Fatalf("schedules = %v, %v", schedules, err)
	}
	req, _ := http.NewRequest(http.MethodDelete, api+"/schedules/"+schedules.Items[0].ID, nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete schedule: %v %v", resp, err)
	}
	if code, body := del(); code != http.StatusNoContent {
		t.Fatalf("delete version: status = %d, body = %s", code, body)
	}

	code, body = e2ePost(t, api+"/runs/"+started.RunID+"/rerun", map[string]any{})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "template version "+version.ID+" no longer exists") {
		t.Fatalf("rerun after version delete: status = %d, body = %s; want 400 with the named error", code, body)
	}
}
