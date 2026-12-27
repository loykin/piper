//go:build !windows

package docker

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"testing"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/hostserver"
	hostdocker "github.com/loykin/piper/internal/hostserver/docker"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving/servingdriver"
)

func openServingDockerE2E(t *testing.T) (e *hostdocker.Engine, run func(hostserver.Server, func(hostserver.Exit))) {
	t.Helper()
	image := os.Getenv("PIPER_SERVING_DOCKER_E2E_IMAGE")
	if image == "" {
		t.Skip("set PIPER_SERVING_DOCKER_E2E_IMAGE to run Docker serving e2e")
	}
	client, err := dockerinfra.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ImageInspect(t.Context(), image); err != nil {
		t.Skipf("Docker or its image %q is not available: %v", image, err)
	}
	e = hostdocker.New(client, "serving-e2e") // not the services of a Piper on this host
	return e, func(s hostserver.Server, onExit func(hostserver.Exit)) {
		t.Helper()
		if err := New(Config{}, e).Run(t.Context(), s, servingdriver.RunRequest{
			Driver:  manifest.DriverSpec{Docker: &manifest.DriverDockerSpec{Image: image}},
			Command: []string{"python", "-m", "http.server", strconv.Itoa(s.Port), "--bind", "0.0.0.0"},
		}, onExit); err != nil {
			t.Fatalf("run: %v", err)
		}
	}
}

func crashedService(port int) hostserver.Server {
	return hostserver.Server{ProjectID: "project-a", Name: "crash-service", Port: port, ReadyPath: "/"}
}

// TestServingDockerE2E_CrashHelper starts a service and exits without cleanup, as a
// Piper that crashes while the container keeps running.
func TestServingDockerE2E_CrashHelper(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("PIPER_SERVING_DOCKER_E2E_CRASH_PORT"))
	if err != nil {
		t.Skip("crash helper is only run as a subprocess")
	}
	_, run := openServingDockerE2E(t)
	run(crashedService(port), func(hostserver.Exit) {})
	os.Exit(0)
}

// Start → ready → stop, and again with a crash of Piper before the stop.
func TestServingDockerE2E_DeployStopCrashRecover(t *testing.T) {
	e, run := openServingDockerE2E(t)

	s := hostserver.Server{ProjectID: "project-a", Name: "test-service", Port: enginetest.FreePort(t), ReadyPath: "/"}
	t.Cleanup(func() { _ = e.Stop(context.Background(), s.ProjectID, s.Name) })
	exited := make(chan hostserver.Exit, 1)
	run(s, func(e hostserver.Exit) { exited <- e })
	enginetest.WaitReady(t, e, s)
	if err := e.Stop(t.Context(), s.ProjectID, s.Name); err != nil {
		t.Fatalf("stop: %v", err)
	}
	enginetest.WaitExit(t, exited)

	crashed := crashedService(enginetest.FreePort(t))
	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestServingDockerE2E_CrashHelper$")
	helper.Env = append(os.Environ(), "PIPER_SERVING_DOCKER_E2E_CRASH_PORT="+strconv.Itoa(crashed.Port))
	if out, err := helper.CombinedOutput(); err != nil {
		t.Fatalf("crash helper: %v\n%s", err, out)
	}
	next, _ := openServingDockerE2E(t)
	t.Cleanup(func() { _ = next.Stop(context.Background(), crashed.ProjectID, crashed.Name) })
	found, exits := enginetest.Recover(t, next)
	if len(found) != 1 || found[0] != crashed {
		t.Fatalf("recovered = %+v, want %+v", found, crashed)
	}
	enginetest.WaitReady(t, next, crashed)
	if err := next.Stop(t.Context(), crashed.ProjectID, crashed.Name); err != nil {
		t.Fatalf("stop recovered: %v", err)
	}
	enginetest.WaitExit(t, exits[crashed.Name])
}
