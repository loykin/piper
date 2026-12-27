package docker

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/hostserver"
	hostdocker "github.com/loykin/piper/internal/hostserver/docker"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
)

const (
	e2eKind  = "notebook-e2e" // not the notebooks of a Piper on this host
	e2eToken = "docker-e2e-token"
)

type notebookE2E struct {
	*hostdocker.Engine
	client *dockerclient.Client
	image  string
}

func openDockerNotebookE2E(t *testing.T) notebookE2E {
	t.Helper()
	image := os.Getenv("PIPER_NOTEBOOK_DOCKER_E2E_IMAGE")
	if image == "" {
		t.Skip("set PIPER_NOTEBOOK_DOCKER_E2E_IMAGE to run Docker notebook e2e")
	}
	client, err := dockerinfra.NewClient()
	if err != nil {
		t.Fatalf("docker client: %v", err)
	}
	if _, err := client.ImageInspect(t.Context(), image); err != nil {
		t.Skipf("Docker or its image %q is not available: %v", image, err)
	}
	return notebookE2E{hostdocker.New(client, e2eKind), client, image}
}

func e2eServer(name string, port int) hostserver.Server {
	return hostserver.Server{ProjectID: "e2e", Name: name, Port: port, ReadyPath: "/notebooks/" + name + "/proxy/api"}
}

func (n notebookE2E) run(t *testing.T, s hostserver.Server, workDir string) <-chan hostserver.Exit {
	t.Helper()
	d, err := New(Config{}, n.Engine)
	if err != nil {
		t.Fatal(err)
	}
	var spec notebook.Notebook
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{DriverDockerSpec: manifest.DriverDockerSpec{Image: n.image}}
	exited := make(chan hostserver.Exit, 1)
	if err := d.Run(t.Context(), s, notebookdriver.RunRequest{
		Spec: spec, WorkDir: workDir, Token: e2eToken, BaseURL: strings.TrimSuffix(s.ReadyPath, "api"),
	}, func(e hostserver.Exit) { exited <- e }); err != nil {
		t.Fatalf("run docker notebook: %v", err)
	}
	return exited
}

func (n notebookE2E) stop(t *testing.T, s hostserver.Server) {
	t.Helper()
	if err := n.Stop(t.Context(), s.ProjectID, s.Name); err != nil {
		t.Fatalf("stop docker notebook: %v", err)
	}
}

// awaitStatus returns when s answers, and accepts the token.
func (n notebookE2E) awaitStatus(t *testing.T, s hostserver.Server) {
	t.Helper()
	enginetest.WaitReady(t, n, s)
	resp, err := http.Get(s.Endpoint() + s.ReadyPath + "/status?token=" + e2eToken) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestDockerRuntimeE2E_StartStopNotebook(t *testing.T) {
	n := openDockerNotebookE2E(t)
	s, workDir := e2eServer("docker-e2e", enginetest.FreePort(t)), t.TempDir()
	t.Cleanup(func() { _ = n.Stop(context.Background(), s.ProjectID, s.Name) })
	n.run(t, s, workDir)
	n.awaitStatus(t, s)
	// Saving through the server proves the image user can write the bind-mounted
	// work dir; a status check alone passes even when it can't (Linux daemon).
	contents := s.Endpoint() + s.ReadyPath + "/contents/"
	putDockerNotebookFile(t, contents+"e2e.txt?token="+e2eToken, `{"type":"file","format":"text","content":"hello"}`)
	// A directory the image user creates (Jupyter's .ipynb_checkpoints is one)
	// must still be deletable by the server's uid when the volume is removed.
	putDockerNotebookFile(t, contents+"e2e-dir?token="+e2eToken, `{"type":"directory"}`)
	putDockerNotebookFile(t, contents+"e2e-dir/nested.txt?token="+e2eToken, `{"type":"file","format":"text","content":"hello"}`)

	n.stop(t, s)
	if _, err := os.Stat(filepath.Join(workDir, "e2e.txt")); err != nil {
		t.Fatalf("file saved in the notebook should be in the work dir after stop: %v", err)
	}
	if err := os.RemoveAll(workDir); err != nil {
		t.Fatalf("work dir written by the notebook should be deletable by the server: %v", err)
	}
}

func putDockerNotebookFile(t *testing.T, url, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, url, strings.NewReader(body)) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("save file in notebook: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		t.Fatalf("save file in notebook = %d: %s", resp.StatusCode, msg)
	}
}

// Piper crashes, finds the notebook again and stops it; the notebook starts again,
// crashes, and starts and stops once more.
func TestDockerRuntimeE2E_WorkerCrashRecoverRestart(t *testing.T) {
	n, workDir := openDockerNotebookE2E(t), t.TempDir()
	const name = "docker-crash-recover"
	s := e2eServer(name, enginetest.FreePort(t))
	t.Cleanup(func() { _ = n.Stop(context.Background(), s.ProjectID, s.Name) })

	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDockerRuntimeE2E_CrashHelper$")
	helper.Env = append(os.Environ(), "PIPER_DOCKER_E2E_CRASH_PORT="+strconv.Itoa(s.Port), "PIPER_DOCKER_E2E_WORK_DIR="+workDir)
	if output, err := helper.CombinedOutput(); err != nil {
		t.Fatalf("crash helper: %v\n%s", err, output)
	}
	found, exits := enginetest.Recover(t, n)
	if len(found) != 1 || found[0] != s {
		t.Fatalf("recovered = %+v, want %+v", found, s)
	}
	n.awaitStatus(t, s)
	n.stop(t, s)
	enginetest.WaitExit(t, exits[name])

	s = e2eServer(name, enginetest.FreePort(t))
	exited := n.run(t, s, workDir)
	n.awaitStatus(t, s)
	if _, err := n.client.ContainerKill(t.Context(), "piper-"+e2eKind+"-"+s.ID(), dockerclient.ContainerKillOptions{}); err != nil {
		t.Fatalf("crash restarted notebook: %v", err)
	}
	if e := enginetest.WaitExit(t, exited); !e.Failed {
		t.Fatalf("exit = %+v, want failed", e)
	}

	s = e2eServer(name, enginetest.FreePort(t))
	exited = n.run(t, s, workDir)
	n.awaitStatus(t, s)
	n.stop(t, s)
	enginetest.WaitExit(t, exited)
}

// TestDockerRuntimeE2E_CrashHelper starts a notebook and exits without cleanup, as a
// Piper that crashes while the container keeps running.
func TestDockerRuntimeE2E_CrashHelper(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("PIPER_DOCKER_E2E_CRASH_PORT"))
	if err != nil {
		t.Skip("crash helper is only run as a subprocess")
	}
	openDockerNotebookE2E(t).run(t, e2eServer("docker-crash-recover", port), os.Getenv("PIPER_DOCKER_E2E_WORK_DIR"))
	os.Exit(0)
}
