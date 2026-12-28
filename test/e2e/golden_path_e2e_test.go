//go:build golden_e2e

// Golden-path e2e: the flow a user actually takes — launch a notebook, write
// ML code in it, turn it into a pipeline template, run it, let an AI agent
// run a cell in the notebook over MCP — on each runtime,
// against a server configured the way it ships (built-in auth, built-in
// artifact store, workload_key, non-root jupyter image). The pipeline YAML
// is testdata/golden/notebook-template.<runtime>.yaml, which
// frontend/test/golden-templates.test.ts keeps equal to the editor's output,
// so this always runs what the UI submits.
//
// After the flow, runGoldenBoundary checks the project boundary on the same
// server (docs/architecture/overview.md §8 step 10): the run's model is
// served and survives a Restart unchanged, another project's ids answer 404,
// and deleting the project removes its rows and stored objects.
//
// The three runtimes differ only in how the server and its environment come
// up; runGoldenPath and runGoldenBoundary are the same for all of them.
//
//	make test-golden-e2e                         # baremetal + docker
//	PIPER_GOLDEN_K8S_IMAGE=piper/piper:dev make test-golden-e2e   # + k8s
//
// Needs python3 and network access (pip). Docker needs a reachable daemon
// (on Linux set PIPER_GOLDEN_DOCKER_HOST=172.17.0.1); k8s needs kubectl, a
// cluster, and the image already loaded into it.
package e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// The golden flow runs in a project of its own, created as an admin
	// does, so the boundary checks can delete it (the default project
	// cannot be deleted) and use the default project as the other one.
	goldenProject  = "golden"
	goldenNotebook = "ml-nb"
	goldenImage    = "jupyter/minimal-notebook:latest"
)

// goldenNotebookCode reads its parameter as-is, so the run proves the editor's
// n_estimators=120 reaches the notebook as an int.
var goldenNotebookCode = map[string]any{
	"nbformat": 4, "nbformat_minor": 5,
	"metadata": map[string]any{"kernelspec": map[string]any{"name": "python3", "display_name": "Python 3", "language": "python"}},
	"cells": []any{
		map[string]any{"cell_type": "code", "metadata": map[string]any{"tags": []string{"parameters"}}, "source": "n_estimators = 50\n", "outputs": []any{}, "execution_count": nil},
		map[string]any{"cell_type": "code", "metadata": map[string]any{}, "outputs": []any{}, "execution_count": nil, "source": `from sklearn.datasets import load_iris
from sklearn.ensemble import RandomForestClassifier
X, y = load_iris(return_X_y=True)
clf = RandomForestClassifier(n_estimators=n_estimators, random_state=0).fit(X, y)
print("golden n_estimators", n_estimators, type(n_estimators).__name__)
`},
	},
}

func TestGoldenPath_Baremetal(t *testing.T) {
	requireGoldenPython(t)
	port, workloadPort, nbPort := goldenPorts(t)
	base, dataDir := goldenStartServer(t, fmt.Sprintf(`
version: 4
server:
  http_addr: "127.0.0.1:%d"
  data_dir: ./piper-data
runtime:
  type: baremetal
  workload_addr: "127.0.0.1:%d"
notebook:
  notebooks_root: ./notebooks
  port_range: %d-%d
`, port, workloadPort, nbPort, nbPort+19), port)

	env := goldenEnv{base: base, runtime: "baremetal", dataDir: dataDir, controlDir: dataDir, otherProject: "default"}
	runGoldenBoundary(t, env, runGoldenPath(t, env))
}

func TestGoldenPath_Docker(t *testing.T) {
	host := goldenDockerHost(t)
	// Containers reach /store on the workload listener, not on http_addr.
	port, workloadPort, nbPort := goldenPorts(t)
	base, dataDir := goldenStartServer(t, fmt.Sprintf(`
version: 4
server:
  http_addr: ":%d"
  data_dir: ./piper-data
  workload_key: %q
runtime:
  type: docker
  workload_addr: ":%d"
  workload_url: "http://%s:%d"
notebook:
  notebooks_root: ./notebooks
  port_range: %d-%d
`, port, goldenRandom(t), workloadPort, host, workloadPort, nbPort, nbPort+19), port)

	env := goldenEnv{base: base, runtime: "docker", dataDir: dataDir, controlDir: dataDir, otherProject: "default"}
	runGoldenBoundary(t, env, runGoldenPath(t, env))
}

func TestGoldenPath_K8s(t *testing.T) {
	image := os.Getenv("PIPER_GOLDEN_K8S_IMAGE")
	if image == "" {
		t.Skip("set PIPER_GOLDEN_K8S_IMAGE to a piper image loaded into the cluster")
	}
	if out, err := exec.Command("kubectl", "cluster-info").CombinedOutput(); err != nil {
		t.Skipf("kubectl cannot reach a cluster: %v\n%s", err, out)
	}
	ns := fmt.Sprintf("piper-golden-%d", time.Now().Unix())
	base := goldenDeployK8s(t, ns, image)

	// data_dir in deploy/k8s/piper.yaml, on the server pod's volume.
	env := goldenEnv{base: base, runtime: "k8s", namespace: ns, dataDir: "/var/lib/piper", controlDir: "/var/lib/piper", otherProject: "default"}
	runGoldenBoundary(t, env, runGoldenPath(t, env))
}

// goldenFlow is what runGoldenPath leaves behind for the boundary checks.
type goldenFlow struct {
	c          *goldenClient
	templateID string
	runID      string
	volumeID   string
}

// runGoldenPath is the user's flow, identical on every runtime and topology.
func runGoldenPath(t *testing.T, env goldenEnv) goldenFlow {
	t.Helper()
	c := newGoldenClient(t, env.base)
	api := "/api/projects/" + goldenProject
	notebookYAML := goldenNotebookYAML(env)
	templateYAML := goldenTemplate(t, "notebook-template", env)

	// 0. Create the project, on the remote Member when the env names one,
	// once the Home lists that Member as connected.
	project := map[string]string{"id": goldenProject, "name": goldenProject}
	if env.owner != "" {
		goldenWait(t, time.Minute, "Member connected", func() (bool, string) {
			var members []struct {
				ID         string `json:"id"`
				Connection string `json:"connection"`
			}
			c.expect(t, http.MethodGet, "/api/system/federation/members", nil, http.StatusOK, &members)
			for _, m := range members {
				if m.ID == env.owner {
					return m.Connection == "connected", m.Connection
				}
			}
			return false, "not listed"
		})
		project["owner_member_id"] = env.owner
	}
	c.expect(t, http.MethodPost, "/api/projects", project, http.StatusCreated, nil)

	// 1. Launch the notebook and wait until Jupyter answers through the proxy.
	c.expect(t, http.MethodPost, api+"/notebooks", map[string]string{"yaml": notebookYAML}, http.StatusCreated, nil)
	t.Cleanup(func() { c.do(t, http.MethodDelete, api+"/notebooks/"+goldenNotebook, nil, nil) })
	var nb struct {
		Status   string `json:"status"`
		Reason   string `json:"reason"`
		VolumeID string `json:"volume_id"`
	}
	proxy := "/projects/" + goldenProject + "/notebooks/" + goldenNotebook + "/proxy/"
	goldenWait(t, 10*time.Minute, "notebook running", func() (bool, string) {
		c.expect(t, http.MethodGet, api+"/notebooks/"+goldenNotebook, nil, http.StatusOK, &nb)
		if nb.Status == "failed" {
			t.Fatalf("notebook failed: %s", nb.Reason)
		}
		return nb.Status == "running" && c.do(t, http.MethodGet, proxy+"api/status", nil, nil) == http.StatusOK, nb.Status
	})

	// 2. Write the ML notebook and its requirements, as the user does in JupyterLab.
	c.expect(t, http.MethodPut, proxy+"api/contents/train_iris.ipynb",
		map[string]any{"type": "notebook", "format": "json", "content": goldenNotebookCode}, http.StatusCreated, nil)
	c.expect(t, http.MethodPut, proxy+"api/contents/requirements.txt",
		map[string]any{"type": "file", "format": "text", "content": "scikit-learn\n"}, http.StatusCreated, nil)

	// 3. Submit the template the editor produces.
	var tpl struct {
		ID   string `json:"id"`
		YAML string `json:"yaml"`
	}
	c.expect(t, http.MethodPost, api+"/pipeline-templates",
		map[string]string{"yaml": templateYAML, "volume_id": nb.VolumeID}, http.StatusCreated, &tpl)
	// The template is stored as submitted (ADR 0012).
	if tpl.YAML != templateYAML {
		t.Fatalf("stored template yaml:\n%s\nwant:\n%s", tpl.YAML, templateYAML)
	}

	// 4. Run it.
	runID := goldenRunTemplate(t, c, tpl.ID, map[string]any{})

	// 5. The executed notebook is an artifact, and the parameter arrived typed.
	if executed := goldenExecutedNotebook(t, c, runID); !strings.Contains(executed, "golden n_estimators 120 int") {
		t.Fatalf("executed notebook does not show an int parameter:\n%s", executed)
	}

	// 6. A run whose second step failed is retried once its cause is fixed.
	goldenRetry(t, c, templateYAML)

	// 7. An AI agent works in the running notebook over MCP with an agent
	// token (golden_mcp_e2e_test.go).
	goldenAgentOverMCP(t, env.base, c)
	return goldenFlow{c: c, templateID: tpl.ID, runID: runID, volumeID: nb.VolumeID}
}

// goldenRunTemplate runs a template version in the golden project and waits
// until the run succeeds; it returns the run id.
func goldenRunTemplate(t *testing.T, c *goldenClient, templateID string, body map[string]any) string {
	t.Helper()
	api := "/api/projects/" + goldenProject
	var run struct {
		RunID string `json:"run_id"`
	}
	c.expect(t, http.MethodPost, api+"/pipeline-templates/"+templateID+"/run", body, http.StatusCreated, &run)
	var status struct {
		Run struct {
			Status string `json:"status"`
		} `json:"run"`
	}
	goldenWait(t, 10*time.Minute, "run finished", func() (bool, string) {
		c.expect(t, http.MethodGet, api+"/runs/"+run.RunID, nil, http.StatusOK, &status)
		s := status.Run.Status
		return s == "success" || s == "failed" || s == "canceled", s
	})
	if status.Run.Status != "success" {
		var logs bytes.Buffer
		c.do(t, http.MethodGet, api+"/runs/"+run.RunID+"/steps/task-1/logs", nil, &logs)
		t.Fatalf("run %s = %s\n%s", run.RunID, status.Run.Status, logs.String())
	}
	return run.RunID
}

// goldenRetry runs two steps on the runtime of templateYAML's defaults. The
// second fails while the credential says "closed"; after a rotation, Retry
// continues the same run: the first step does not run again and the second
// reads its artifact.
func goldenRetry(t *testing.T, c *goldenClient, templateYAML string) {
	t.Helper()
	api := "/api/projects/" + goldenProject
	defaults, _, ok := strings.Cut(templateYAML, "  steps:\n")
	if !ok {
		t.Fatalf("no steps in the template:\n%s", templateYAML)
	}
	// A pipeline of its own: the service deployed later takes iris's latest run.
	yaml := strings.Replace(defaults, `name: "iris"`, `name: "retried"`, 1) + `  steps:
    - name: prep
      run:
        command: ["sh", "-c", "echo from-prep > $PIPER_OUTPUT_DIR/data.txt"]
      outputs:
        - name: data
          path: data.txt
    - name: train
      depends_on: [prep]
      run:
        command: ["sh", "-c", "test $GATE = open && cp $PIPER_INPUT_DIR/data/data.txt $PIPER_OUTPUT_DIR/model.txt"]
      inputs:
        - name: data
          from: prep/data
      outputs:
        - name: model
          path: model.txt
      options:
        env:
          - name: GATE
            valueFrom:
              credentialRef:
                name: retry-gate
                key: gate
`
	c.expect(t, http.MethodPost, api+"/credentials",
		map[string]any{"name": "retry-gate", "kind": "generic", "data": map[string]string{"gate": "closed"}}, http.StatusCreated, nil)
	var created struct {
		RunID string `json:"run_id"`
	}
	c.expect(t, http.MethodPost, api+"/runs", map[string]string{"yaml": yaml}, http.StatusCreated, &created)
	run := api + "/runs/" + created.RunID

	// ended waits for the run's end and checks each step's status and attempts.
	ended := func(want string, steps map[string]string) {
		t.Helper()
		var detail struct {
			Run struct {
				Status string `json:"status"`
			} `json:"run"`
			Steps []struct {
				Name     string `json:"step_name"`
				Status   string `json:"status"`
				Attempts int    `json:"attempts"`
				Error    string `json:"error"`
			} `json:"steps"`
		}
		goldenWait(t, 5*time.Minute, "retried run "+want, func() (bool, string) {
			c.expect(t, http.MethodGet, run, nil, http.StatusOK, &detail)
			return detail.Run.Status != "running", detail.Run.Status
		})
		if detail.Run.Status != want || len(detail.Steps) != len(steps) {
			t.Fatalf("run %s = %+v, want %s", created.RunID, detail, want)
		}
		for _, s := range detail.Steps {
			if got := fmt.Sprintf("%s attempt %d", s.Status, s.Attempts); got != steps[s.Name] {
				t.Fatalf("step %s = %s (%s), want %s", s.Name, got, s.Error, steps[s.Name])
			}
		}
	}
	ended("failed", map[string]string{"prep": "done attempt 1", "train": "failed attempt 1"})

	c.expect(t, http.MethodPost, api+"/credentials/retry-gate/rotate",
		map[string]any{"data": map[string]string{"gate": "open"}}, http.StatusNoContent, nil)
	c.expect(t, http.MethodPost, run+"/retry", nil, http.StatusOK, nil)
	ended("success", map[string]string{"prep": "done attempt 1", "train": "done attempt 2"})
	var model bytes.Buffer
	if code := c.do(t, http.MethodGet, run+"/artifacts/train/model/model.txt", nil, &model); code != http.StatusOK || model.String() != "from-prep\n" {
		t.Fatalf("model of the retried run = %d %q, want what prep wrote", code, model.String())
	}
	c.expect(t, http.MethodPost, run+"/retry", nil, http.StatusConflict, nil)
}

// goldenExecutedNotebook downloads a run's executed notebook artifact.
func goldenExecutedNotebook(t *testing.T, c *goldenClient, runID string) string {
	t.Helper()
	var executed bytes.Buffer
	if code := c.do(t, http.MethodGet, "/api/projects/"+goldenProject+"/runs/"+runID+"/artifacts/task-1/executed-notebook/executed.ipynb", nil, &executed); code != http.StatusOK {
		t.Fatalf("executed notebook artifact of run %s: status %d", runID, code)
	}
	return executed.String()
}

// goldenNotebookYAML is the notebook the user launches on env's runtime.
func goldenNotebookYAML(env goldenEnv) string {
	driver := ""
	switch env.runtime {
	case "docker":
		driver = fmt.Sprintf("    docker:\n      image: %q\n", goldenImage)
	case "k8s":
		driver = fmt.Sprintf("    k8s:\n      image: %q\n      namespace: %q\n", goldenImage, env.namespace)
	}
	volume := ""
	if env.runtime == "k8s" {
		volume = "  volume:\n    size: 1Gi\n"
	}
	return fmt.Sprintf(`apiVersion: piper/v1
kind: Notebook
metadata:
  name: %s
spec:
%s  driver:
    placement:
      runtime: %s
%s`, goldenNotebook, volume, env.runtime, driver)
}

// goldenTemplate reads the frontend-generated fixture name.<runtime>.yaml;
// for k8s it swaps in the test namespace for the placeholder the frontend
// test uses.
func goldenTemplate(t *testing.T, name string, env goldenEnv) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "golden", name+"."+env.runtime+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yaml := string(data)
	if env.namespace != "" {
		yaml = strings.ReplaceAll(yaml, `"piper-golden"`, fmt.Sprintf("%q", env.namespace))
	}
	return yaml
}

// ── server environments ─────────────────────────────────────────────────────

var (
	goldenBuildOnce sync.Once
	goldenBinDir    string
	goldenBuildErr  error
)

// goldenBinary builds the server and, beside it, the Linux agent the docker
// runtime mounts into step containers (piper-<arch>).
func goldenBinary(t *testing.T) string {
	t.Helper()
	goldenBuildOnce.Do(func() {
		goldenBinDir, goldenBuildErr = os.MkdirTemp("", "piper-golden-bin-")
		if goldenBuildErr != nil {
			return
		}
		build := func(env []string, out string) error {
			cmd := exec.Command("go", "build", "-o", filepath.Join(goldenBinDir, out), "./cmd/piper")
			cmd.Dir = repoRoot
			cmd.Env = append(os.Environ(), env...)
			if b, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("go build %s: %v\n%s", out, err, b)
			}
			return nil
		}
		if goldenBuildErr = build(nil, "piper"); goldenBuildErr != nil {
			return
		}
		goldenBuildErr = build([]string{"GOOS=linux", "GOARCH=" + runtime.GOARCH, "CGO_ENABLED=0"}, "piper-"+runtime.GOARCH)
	})
	if goldenBuildErr != nil {
		t.Fatal(goldenBuildErr)
	}
	return filepath.Join(goldenBinDir, "piper")
}

// goldenStartServer starts the server from config (whose data_dir is
// ./piper-data) and returns its URL and its data directory.
func goldenStartServer(t *testing.T, config string, port int) (string, string) {
	t.Helper()
	bin := goldenBinary(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "piper.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "server", "--config", "piper.yaml")
	cmd.Dir = dir
	logFile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = logFile.Close()
		if t.Failed() {
			if b, err := os.ReadFile(logFile.Name()); err == nil {
				t.Logf("server log:\n%s", b)
			}
		}
	})
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	goldenWait(t, time.Minute, "server health", func() (bool, string) {
		resp, err := http.Get(base + "/health")
		if err != nil {
			return false, err.Error()
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK, resp.Status
	})
	return base, filepath.Join(dir, "piper-data")
}

// goldenDeployK8s applies deploy/k8s as shipped, into its own namespace, with
// only the namespace and image changed, and port-forwards to it.
func goldenDeployK8s(t *testing.T, ns, image string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"kustomization.yaml", "namespace.yaml", "rbac.yaml", "server.yaml", "piper.yaml"} {
		data, err := os.ReadFile(filepath.Join(repoRoot, "deploy", "k8s", name))
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		s = strings.ReplaceAll(s, "namespace: piper\n", "namespace: "+ns+"\n")
		s = strings.ReplaceAll(s, "piper-server.piper.svc", "piper-server."+ns+".svc")
		s = strings.ReplaceAll(s, "piper-workload.piper.svc", "piper-workload."+ns+".svc")
		s = strings.ReplaceAll(s, "ghcr.io/loykin/piper:latest", image)
		if name == "namespace.yaml" {
			s = strings.ReplaceAll(s, "name: piper\n", "name: "+ns+"\n")
		}
		if name == "piper.yaml" {
			s = strings.ReplaceAll(s, "\n    - piper\n", "\n    - "+ns+"\n")
			// The image under test is not a published one.
			s = strings.Replace(s, "\nruntime:\n", "\nruntime:\n  pipeline_runner: {image: "+image+"}\n", 1)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	goldenKubectl(t, "apply", "-f", filepath.Join(dir, "namespace.yaml"))
	t.Cleanup(func() { _ = exec.Command("kubectl", "delete", "namespace", ns, "--wait=false").Run() })
	goldenKubectl(t, "-n", ns, "create", "secret", "generic", "piper-server-secrets",
		"--from-literal=auth_signing_key="+goldenRandom(t),
		// Same shape deploy/k8s/server-secret.example.yaml documents: base64 of 32 bytes.
		"--from-literal=secret_encryption_key="+goldenKey(t),
		"--from-literal=workload_key="+goldenRandom(t),
		"--from-literal=metrics_token="+goldenRandom(t))
	goldenKubectl(t, "apply", "-k", dir)
	if out, err := exec.Command("kubectl", "-n", ns, "rollout", "status", "deploy/piper-server", "--timeout=180s").CombinedOutput(); err != nil {
		state, _ := exec.Command("kubectl", "-n", ns, "get", "pods,pvc", "-o", "wide").CombinedOutput()
		logs, _ := exec.Command("kubectl", "-n", ns, "logs", "deploy/piper-server", "--previous", "--tail=40").CombinedOutput()
		t.Fatalf("piper-server rollout: %v\n%s\n%s\n%s", err, out, state, logs)
	}

	port := goldenFreePort(t)
	pf := exec.Command("kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", port))
	if err := pf.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pf.Process.Kill(); _ = pf.Wait() })
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	goldenWait(t, time.Minute, "port-forward", func() (bool, string) {
		resp, err := http.Get(base + "/health")
		if err != nil {
			return false, err.Error()
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK, resp.Status
	})
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("kubectl", "-n", ns, "logs", "deploy/piper-server", "--tail=80").CombinedOutput()
			t.Logf("piper-server logs:\n%s", out)
		}
	})
	return base
}

// ── client ──────────────────────────────────────────────────────────────────

type goldenClient struct {
	base string
	http *http.Client
}

// newGoldenClient creates the first admin through the bootstrap endpoint, as
// the UI's first-run screen does, and signs in.
func newGoldenClient(t *testing.T, base string) *goldenClient {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &goldenClient{base: base, http: &http.Client{Jar: jar, Timeout: 2 * time.Minute}}
	creds := map[string]string{"username": "golden", "password": "Golden-" + goldenRandom(t)[:16]}
	c.expect(t, http.MethodPost, "/api/auth/bootstrap", creds, http.StatusCreated, nil)
	c.expect(t, http.MethodPost, "/api/auth/login", creds, http.StatusOK, nil)
	return c
}

// do sends a request (JSON body when body != nil) and returns the status,
// copying the response body into out when it is an io.Writer or decoding JSON
// into it otherwise. Jupyter's XSRF cookie, when present, is echoed back.
// An expired session is refreshed once and the request retried, as the UI
// does (frontend/src/lib/api.ts).
func (c *goldenClient) do(t *testing.T, method, path string, body, out any) int {
	t.Helper()
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		payload = b
	}
	send := func() *http.Response {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequest(method, c.base+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if u, err := url.Parse(c.base + path); err == nil {
			for _, ck := range c.http.Jar.Cookies(u) {
				if ck.Name == "_xsrf" {
					req.Header.Set("X-XSRFToken", ck.Value)
				}
			}
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil
		}
		return resp
	}
	resp := send()
	if resp != nil && resp.StatusCode == http.StatusUnauthorized && !strings.HasPrefix(path, "/api/auth/") && c.refresh() {
		_ = resp.Body.Close()
		resp = send()
	}
	if resp == nil {
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	switch o := out.(type) {
	case nil:
		_, _ = io.Copy(io.Discard, resp.Body)
	case io.Writer:
		_, _ = io.Copy(o, resp.Body)
	default:
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 300 {
			if err := json.Unmarshal(b, out); err != nil {
				t.Fatalf("%s %s: decode %q: %v", method, path, b, err)
			}
		} else {
			t.Logf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
	}
	return resp.StatusCode
}

// refresh rotates the session with the refresh cookie.
func (c *goldenClient) refresh() bool {
	resp, err := c.http.Post(c.base+"/api/auth/refresh", "application/json", nil)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (c *goldenClient) expect(t *testing.T, method, path string, body any, want int, out any) {
	t.Helper()
	var buf bytes.Buffer
	sink := out
	if out == nil {
		sink = &buf
	}
	if got := c.do(t, method, path, body, sink); got != want {
		t.Fatalf("%s %s = %d, want %d %s", method, path, got, want, buf.String())
	}
}

// ── helpers ─────────────────────────────────────────────────────────────────

func goldenWait(t *testing.T, timeout time.Duration, what string, done func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		ok, state := done()
		if ok {
			return
		}
		last = state
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("timed out waiting for %s (last: %s)", what, last)
}

func goldenFreePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// goldenPorts returns the control port, the workload port and the first of
// 20 notebook ports, which start above both server ports. The OS hands out
// free ports in sequence, so the workload port is often the control port
// plus one; a notebook port range starting at port+1 would then cover it,
// and a notebook container published on that port shadows the workload
// listener for containers dialling host.docker.internal (the notebook
// driver's free-port probe binds 127.0.0.1 only and does not see the
// server's wildcard listener on macOS).
func goldenPorts(t *testing.T) (port, workloadPort, notebookStart int) {
	t.Helper()
	port, workloadPort = goldenFreePort(t), goldenFreePort(t)
	return port, workloadPort, max(port, workloadPort) + 1
}

func goldenRandom(t *testing.T) string {
	t.Helper()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func goldenKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func goldenKubectl(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("kubectl", args...).CombinedOutput(); err != nil {
		t.Fatalf("kubectl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// goldenDockerHost skips the test without a reachable docker daemon and
// returns the host containers reach the server's workload listener at:
// Docker Desktop resolves host.docker.internal; on a Linux daemon use the
// bridge gateway (PIPER_GOLDEN_DOCKER_HOST=172.17.0.1), as a Linux install
// would.
func goldenDockerHost(t *testing.T) string {
	t.Helper()
	if out, err := exec.Command("docker", "info").CombinedOutput(); err != nil {
		t.Skipf("docker daemon not reachable: %v\n%s", err, out)
	}
	if host := os.Getenv("PIPER_GOLDEN_DOCKER_HOST"); host != "" {
		return host
	}
	return "host.docker.internal"
}

func requireGoldenPython(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("python3", "-m", "venv", "--help").CombinedOutput(); err != nil {
		t.Skipf("python3 with venv is required: %v (%s)", err, out)
	}
}
