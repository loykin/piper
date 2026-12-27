//go:build golden_e2e

// Boundary e2e (docs/architecture/overview.md §8 step 10), run on the server
// and the project the golden path leaves behind, so each runtime pays for
// one server, one notebook and one template:
//
//   - P2: the run's model is served, and a Restart keeps serving the run it
//     was deployed with although a newer successful run exists;
//   - the example pipeline the UI offers trains, deploys and answers, and the
//     files a service uses cannot be deleted while the rest can;
//   - P1: another project's ids answer 404 over HTTP, through the API and
//     the browser proxies, and a deploy naming another project's run is
//     400 not found;
//   - project delete removes the project's rows and every stored object
//     under projects/<p>/.
//
// The same checks run on a single installation and, through a Home, on a
// remote Member that owns the project (golden_federation_e2e_test.go).
package e2e

import (
	"bytes"
	"database/sql"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/loykin/piper/internal/objectkey"
)

const (
	goldenService = "iris-svc"
	goldenUpload  = "iris-weights"
	goldenExample = "house-price"
)

// goldenEnv is where a golden installation runs and how to read its data
// directories: local paths for baremetal and docker, paths in the server
// pod for k8s. A single installation has one data directory for both
// planes; a Home+Member topology has the Home's (control.db) and the
// Member's (execution.db, store, work and cache roots).
type goldenEnv struct {
	base         string // the URL users reach: the installation or the Home
	runtime      string // baremetal, docker or k8s
	namespace    string // k8s only
	dataDir      string // the execution plane's data_dir
	controlDir   string // the control plane's data_dir
	owner        string // owner_member_id of the golden project; empty: the Local Member
	otherProject string // an existing project of the same owner, for the boundary checks
}

func runGoldenBoundary(t *testing.T, env goldenEnv, flow goldenFlow) {
	t.Helper()
	if t.Failed() {
		return
	}
	// Stops the service if the project delete below does not get to it.
	t.Cleanup(func() {
		for _, name := range []string{goldenService, goldenExample} {
			flow.c.do(t, http.MethodDelete, "/api/projects/"+goldenProject+"/services/"+name, nil, nil)
		}
	})
	t.Run("ServeRestartKeepsDeployedRun", func(t *testing.T) { goldenServeRestart(t, env, flow) })
	t.Run("ExampleIsServedAndItsFilesKept", func(t *testing.T) { goldenExampleServed(t, env, flow) })
	t.Run("OtherProjectIDsAreNotFound", func(t *testing.T) { goldenOtherProjectIDs(t, env, flow) })
	t.Run("ProjectDeleteRemovesRowsAndObjects", func(t *testing.T) { goldenProjectDelete(t, env, flow) })
}

// goldenServeRestart deploys a ModelService on the golden run's executed
// notebook (run: latest), reads the model through the predict proxy, runs
// the template again with another parameter, restarts the service and
// checks that it still serves the first run's model (overview §2.2, A3).
func goldenServeRestart(t *testing.T, env goldenEnv, flow goldenFlow) {
	c := flow.c
	api := "/api/projects/" + goldenProject
	var svc struct {
		RunID string `json:"run_id"`
	}
	c.expect(t, http.MethodPost, api+"/services", map[string]string{"yaml": goldenServiceYAML(t, env, goldenService, "latest")}, http.StatusCreated, &svc)
	if svc.RunID != flow.runID {
		t.Fatalf("service run_id after deploy = %q, want the golden run %q", svc.RunID, flow.runID)
	}
	if served := goldenServed(t, c, goldenService, "/executed.ipynb"); !strings.Contains(served, "golden n_estimators 120 int") {
		t.Fatalf("service does not serve the golden run's model:\n%s", served)
	}

	newer := goldenRunTemplate(t, c, flow.templateID, map[string]any{"params": map[string]any{"n_estimators": 7}})
	if executed := goldenExecutedNotebook(t, c, newer); !strings.Contains(executed, "golden n_estimators 7 ") {
		t.Fatalf("newer run %s did not take n_estimators=7:\n%s", newer, executed)
	}

	c.expect(t, http.MethodPost, api+"/services/"+goldenService+"/restart", nil, http.StatusNoContent, nil)
	c.expect(t, http.MethodGet, api+"/services/"+goldenService, nil, http.StatusOK, &svc)
	if svc.RunID != flow.runID {
		t.Fatalf("service run_id after restart = %q, want the deployed run %q (newer run %s)", svc.RunID, flow.runID, newer)
	}
	served := goldenServed(t, c, goldenService, "/executed.ipynb")
	if !strings.Contains(served, "golden n_estimators 120 int") || strings.Contains(served, "golden n_estimators 7 ") {
		t.Fatalf("service serves another model after restart:\n%s", served)
	}
}

// goldenServed waits until a service is running and returns what it answers
// at path, read through the predict proxy.
func goldenServed(t *testing.T, c *goldenClient, service, path string) string {
	t.Helper()
	api := "/api/projects/" + goldenProject
	var svc struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	var body bytes.Buffer
	goldenWait(t, 10*time.Minute, "service serving", func() (bool, string) {
		c.expect(t, http.MethodGet, api+"/services/"+service, nil, http.StatusOK, &svc)
		if svc.Status == "failed" {
			t.Fatalf("service failed: %s", svc.Reason)
		}
		if svc.Status != "running" {
			return false, svc.Status
		}
		body.Reset()
		code := c.do(t, http.MethodGet, "/projects/"+goldenProject+"/services/predict/"+service+path, nil, &body)
		return code == http.StatusOK, fmt.Sprintf("running, proxy %d", code)
	})
	return body.String()
}

// goldenExampleServed takes the example's way: submit the YAML the UI adds,
// run it, deploy its model with the deploy form's Custom command, ask for a
// price. The run's files then answer 409 to a delete and the service still
// answers; an artifact folder of a run no service uses is deleted.
func goldenExampleServed(t *testing.T, env goldenEnv, flow goldenFlow) {
	c := flow.c
	api := "/api/projects/" + goldenProject
	var tpl struct {
		ID string `json:"id"`
	}
	c.expect(t, http.MethodPost, api+"/pipeline-templates",
		map[string]string{"yaml": goldenTemplate(t, "example", env)}, http.StatusCreated, &tpl)
	run := goldenRunTemplate(t, c, tpl.ID, map[string]any{})

	driver := ""
	switch env.runtime {
	case "docker":
		driver = "    docker:\n      image: \"python:3.12-slim\"\n"
	case "k8s":
		driver = fmt.Sprintf("    k8s:\n      image: \"python:3.12-slim\"\n      namespace: %q\n", env.namespace)
	}
	c.expect(t, http.MethodPost, api+"/services", map[string]string{"yaml": fmt.Sprintf(`apiVersion: piper/v1
kind: ModelService
metadata:
  name: %s
spec:
  model:
    from_artifact: {pipeline: example-house-price, step: train, artifact: model, run: %q}
  run:
    command: ["python3", "$PIPER_MODEL_DIR/serve.py"]
    port: 8017
    health_path: /
  driver:
    placement:
      runtime: %s
%s`, goldenExample, run, env.runtime, driver)}, http.StatusCreated, nil)
	const want = `{"size": 90.0, "price": 271.1}`
	if got := goldenServed(t, c, goldenExample, "/?size=90"); got != want {
		t.Fatalf("the example answers %q, want %q", got, want)
	}

	for _, path := range []string{"/runs/" + run, "/runs/" + run + "/train/model/model.json"} {
		var refused bytes.Buffer
		if code := c.do(t, http.MethodDelete, api+"/files"+path, nil, &refused); code != http.StatusConflict || !strings.Contains(refused.String(), goldenExample) {
			t.Fatalf("delete %s of a served run = %d %s, want 409 naming %s", path, code, refused.String(), goldenExample)
		}
	}
	if got := goldenServed(t, c, goldenExample, "/?size=90"); got != want {
		t.Fatalf("the example answers %q after a refused delete, want %q", got, want)
	}

	unused := goldenRunTemplate(t, c, tpl.ID, map[string]any{})
	folder := api + "/files/runs/" + unused + "/train"
	c.expect(t, http.MethodDelete, folder, nil, http.StatusNoContent, nil)
	c.expect(t, http.MethodGet, folder+"/model/model.json", nil, http.StatusNotFound, nil)
	c.expect(t, http.MethodGet, api+"/files/runs/"+unused+"/prepare/data/houses.csv", nil, http.StatusOK, nil)
	c.expect(t, http.MethodGet, api+"/runs/"+unused, nil, http.StatusOK, nil)
}

// goldenServiceYAML serves the iris pipeline's executed notebook artifact of
// run (an id or "latest") with python's http.server, on the golden runtime.
func goldenServiceYAML(t *testing.T, env goldenEnv, name, run string) string {
	t.Helper()
	port, bind, driver := 8080, "0.0.0.0", ""
	switch env.runtime {
	case "baremetal":
		port, bind = goldenFreePort(t), "127.0.0.1"
	case "docker":
		port = goldenFreePort(t)
		driver = fmt.Sprintf("    docker:\n      image: %q\n", goldenImage)
	case "k8s":
		driver = fmt.Sprintf("    k8s:\n      image: %q\n      namespace: %q\n", goldenImage, env.namespace)
	}
	return fmt.Sprintf(`apiVersion: piper/v1
kind: ModelService
metadata:
  name: %s
spec:
  model:
    from_artifact: {pipeline: iris, step: task-1, artifact: executed-notebook, run: %q}
  run:
    command: ["python3", "-m", "http.server", "%d", "--bind", %q, "--directory", "$PIPER_MODEL_DIR"]
    port: %d
    health_path: /
  driver:
    placement:
      runtime: %s
%s`, name, run, port, bind, port, env.runtime, driver)
}

// goldenOtherProjectIDs asks env.otherProject for every
// resource the golden project owns, by the golden project's ids: each
// answers 404, and nothing changes in the golden project.
func goldenOtherProjectIDs(t *testing.T, env goldenEnv, flow goldenFlow) {
	c := flow.c
	api := "/api/projects/" + goldenProject

	// An upload and a schedule, so every kind of project-owned id is real.
	goldenPostUpload(t, c, goldenUpload, "weights.txt", "golden-weights")
	var schedule struct {
		ID string `json:"id"`
	}
	c.expect(t, http.MethodPost, api+"/pipeline-templates/"+flow.templateID+"/deploy",
		map[string]any{"cron": "0 0 1 1 *", "enabled": false}, http.StatusCreated, &schedule)

	other := "/api/projects/" + env.otherProject
	run := other + "/runs/" + flow.runID
	tpl := other + "/pipeline-templates/" + flow.templateID
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, run},
		{http.MethodGet, run + "/steps"},
		{http.MethodGet, run + "/steps/task-1/logs"},
		{http.MethodGet, run + "/artifacts"},
		{http.MethodGet, run + "/artifacts/task-1/executed-notebook/executed.ipynb"},
		{http.MethodGet, run + "/metrics"},
		{http.MethodPost, run + "/rerun"},
		{http.MethodPost, run + "/retry"},
		{http.MethodPost, run + "/cancel"},
		{http.MethodGet, tpl},
		{http.MethodPost, tpl + "/run"},
		{http.MethodGet, other + "/notebooks/" + goldenNotebook},
		{http.MethodPost, other + "/notebooks/" + goldenNotebook + "/stop"},
		{http.MethodGet, other + "/notebook-volumes/" + flow.volumeID + "/files"},
		{http.MethodGet, other + "/services/" + goldenService},
		{http.MethodPost, other + "/services/" + goldenService + "/restart"},
		{http.MethodDelete, other + "/services/" + goldenService},
		{http.MethodGet, other + "/uploads/" + goldenUpload},
		{http.MethodGet, other + "/uploads/" + goldenUpload + "/files/weights.txt"},
		{http.MethodDelete, other + "/uploads/" + goldenUpload},
		{http.MethodGet, other + "/files/runs/" + flow.runID + "/task-1/executed-notebook/executed.ipynb"},
		{http.MethodDelete, other + "/files/runs/" + flow.runID},
		{http.MethodGet, other + "/schedules/" + schedule.ID},
		{http.MethodGet, other + "/schedules/" + schedule.ID + "/runs"},
		{http.MethodDelete, other + "/schedules/" + schedule.ID},
		// The browser proxies, outside /api.
		{http.MethodGet, "/projects/" + env.otherProject + "/notebooks/" + goldenNotebook + "/proxy/api/status"},
		{http.MethodGet, "/projects/" + env.otherProject + "/services/predict/" + goldenService + "/executed.ipynb"},
	}
	for _, tc := range cases {
		var body bytes.Buffer
		var payload any
		if tc.method == http.MethodPost {
			payload = map[string]any{}
		}
		if code := c.do(t, tc.method, tc.path, payload, &body); code != http.StatusNotFound {
			t.Errorf("%s %s with %s's id = %d, want 404: %s", tc.method, tc.path, goldenProject, code, body.String())
		}
	}

	// A deploy in the other project that names the golden run is a model
	// that does not exist there (A8).
	var body bytes.Buffer
	code := c.do(t, http.MethodPost, other+"/services", map[string]string{"yaml": goldenServiceYAML(t, env, "foreign-run", flow.runID)}, &body)
	if code != http.StatusBadRequest || !strings.Contains(body.String(), "not found") {
		t.Errorf("deploy naming %s's run in %s = %d %s, want 400 not found", goldenProject, env.otherProject, code, body.String())
	}

	// The golden project's resources are untouched.
	for _, path := range []string{
		api + "/services/" + goldenService,
		api + "/uploads/" + goldenUpload,
		api + "/schedules/" + schedule.ID,
		api + "/runs/" + flow.runID,
	} {
		c.expect(t, http.MethodGet, path, nil, http.StatusOK, nil)
	}
}

// goldenProjectDelete deletes the golden project, which by now owns a
// running notebook and its volume, a template and its snapshot, two runs
// with artifacts, a service, an upload and a schedule, and checks that its
// rows and its projects/<p>/ prefix are gone (docs/playbooks/backend/deletion.md).
func goldenProjectDelete(t *testing.T, env goldenEnv, flow goldenFlow) {
	c := flow.c
	store := filepath.Join(env.dataDir, "store")
	prefix := objectkey.LocalPath(store, objectkey.Project(goldenProject))
	if !env.exists(t, prefix) {
		t.Fatalf("%s does not exist before the delete; the check below would prove nothing", prefix)
	}
	if rows := goldenProjectRows(t, env); rows["runs"] == 0 || rows["services"] == 0 || rows["project_directory"] == 0 {
		t.Fatalf("project rows before the delete = %v; the check below would prove nothing", rows)
	}

	c.expect(t, http.MethodDelete, "/api/projects/"+goldenProject, nil, http.StatusNoContent, nil)
	c.expect(t, http.MethodGet, "/api/projects/"+goldenProject, nil, http.StatusNotFound, nil)

	for _, root := range []string{store, objectkey.WorkRoot(env.dataDir), objectkey.CacheRoot(env.dataDir)} {
		if path := objectkey.LocalPath(root, objectkey.Project(goldenProject)); env.exists(t, path) {
			t.Errorf("%s still exists after the project delete", path)
		}
	}
	if rows := goldenProjectRows(t, env); len(rows) > 0 {
		t.Errorf("rows of %s left after the project delete: %v", goldenProject, rows)
	}
	// The other project is untouched.
	c.expect(t, http.MethodGet, "/api/projects/"+env.otherProject, nil, http.StatusOK, nil)
}

// goldenRetainedTables keep a project id without an FK on purpose: the
// history tables follow retention, not the project's lifecycle
// (docs/playbooks/backend/deletion.md), and the federation audit log
// records events about projects.
var goldenRetainedTables = map[string]bool{
	"notebook_history":        true,
	"service_history":         true,
	"federation_audit_events": true,
}

// goldenProjectRows counts the golden project's rows in both planes'
// databases (the Home's control.db and the owner's execution.db): its
// projects / project_directory row and every row of a table with a
// project_id column. Only non-zero counts are returned.
func goldenProjectRows(t *testing.T, env goldenEnv) map[string]int {
	t.Helper()
	rows := map[string]int{}
	for _, plane := range []struct{ dir, name string }{{env.controlDir, "control.db"}, {env.dataDir, "execution.db"}} {
		name := plane.name
		db, err := sql.Open("sqlite", env.database(t, plane.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		count := func(table, column string) {
			var n int
			if err := db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %q WHERE %q = ?", table, column), goldenProject).Scan(&n); err != nil {
				t.Fatalf("%s: count %s: %v", name, table, err)
			}
			if n > 0 {
				rows[table] = n
			}
		}
		tables, err := db.Query(`SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
			WHERE m.type = 'table' AND c.name = 'project_id'`)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for tables.Next() {
			var table string
			if err := tables.Scan(&table); err != nil {
				t.Fatal(err)
			}
			names = append(names, table)
		}
		_ = tables.Close()
		for _, table := range names {
			if !goldenRetainedTables[table] {
				count(table, "project_id")
			}
		}
		if name == "control.db" {
			count("project_directory", "id")
		} else {
			count("projects", "id")
		}
		_ = db.Close()
	}
	return rows
}

// exists reports whether path exists in the server's data directory.
func (e goldenEnv) exists(t *testing.T, path string) bool {
	t.Helper()
	if e.runtime != "k8s" {
		_, err := os.Stat(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return err == nil
	}
	out := e.serverExec(t, "sh", "-c", `if [ -e "$1" ]; then echo yes; else echo no; fi`, "sh", path)
	return strings.TrimSpace(string(out)) == "yes"
}

// database returns a local path to one plane's SQLite database in dataDir:
// the file itself, or for k8s a copy of it and its WAL taken from the
// server pod.
func (e goldenEnv) database(t *testing.T, dataDir, name string) string {
	t.Helper()
	if e.runtime != "k8s" {
		return filepath.Join(dataDir, name)
	}
	dir := t.TempDir()
	for _, file := range []string{name, name + "-wal"} {
		data := e.serverExec(t, "sh", "-c", `cat "$1" 2>/dev/null || true`, "sh", dataDir+"/"+file)
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, name)
}

func (e goldenEnv) serverExec(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("kubectl", append([]string{"-n", e.namespace, "exec", "deploy/piper-server", "-c", "piper", "--"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("kubectl exec %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return out
}

// goldenPostUpload creates a one-file upload in the golden project.
func goldenPostUpload(t *testing.T, c *goldenClient, name, path, content string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("name", name); err != nil {
		t.Fatal(err)
	}
	fw, err := w.CreateFormFile("files", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := c.http.Post(c.base+"/api/projects/"+goldenProject+"/uploads", w.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		var body bytes.Buffer
		_, _ = body.ReadFrom(resp.Body)
		t.Fatalf("POST uploads = %d %s", resp.StatusCode, body.String())
	}
}
