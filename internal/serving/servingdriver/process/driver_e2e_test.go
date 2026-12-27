//go:build !windows

package process

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"testing"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// TestServingProcessE2EHttpHelper runs as a subprocess acting as the model
// serving process. It listens on PIPER_SERVING_E2E_PORT and blocks until killed.
func TestServingProcessE2EHttpHelper(t *testing.T) {
	if os.Getenv("PIPER_SERVING_E2E_HTTP_HELPER") != "1" {
		t.Skip("only runs as a subprocess")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PIPER_SERVING_E2E_PORT"))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = http.Serve(ln, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { fmt.Println("request:", r.URL.Path) }))
	}()
	fmt.Println("serving e2e helper ready")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	<-sigCh
}

func runHelper(t *testing.T, e *hostprocess.Engine, s hostserver.Server, onExit func(hostserver.Exit)) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := New(e).Run(t.Context(), s, servingdriver.RunRequest{
		Command: []string{executable, "-test.run=^TestServingProcessE2EHttpHelper$"},
		Env:     map[string]string{"PIPER_SERVING_E2E_HTTP_HELPER": "1", "PIPER_SERVING_E2E_PORT": strconv.Itoa(s.Port)},
	}, onExit); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func crashedService(port int) hostserver.Server {
	return hostserver.Server{ProjectID: "project-a", Name: "crash-service", Port: port, ReadyPath: "/"}
}

// TestServingProcessE2E_CrashHelper starts a service and exits without cleanup, as a
// Piper that crashes while the service keeps running.
func TestServingProcessE2E_CrashHelper(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("PIPER_SERVING_E2E_CRASH_PORT"))
	if err != nil {
		t.Skip("only runs as a subprocess")
	}
	e, s := hostprocess.New(os.Getenv("PIPER_SERVING_E2E_DIR")), crashedService(port)
	runHelper(t, e, s, func(hostserver.Exit) {})
	enginetest.WaitReady(t, e, s)
	os.Exit(0)
}

// Start → ready → stop → log, and again with a crash of Piper before the stop.
func TestServingProcessE2E_DeployStopCrashRecover(t *testing.T) {
	if os.Getenv("PIPER_SERVING_PROCESS_E2E") != "1" {
		t.Skip("set PIPER_SERVING_PROCESS_E2E=1 to run serving process e2e")
	}
	dir := t.TempDir()
	e := hostprocess.New(dir)

	s := hostserver.Server{ProjectID: "project-a", Name: "test-service", Port: enginetest.FreePort(t), ReadyPath: "/"}
	t.Cleanup(func() { _ = e.Stop(context.Background(), s.ProjectID, s.Name) })
	exited := make(chan hostserver.Exit, 1)
	runHelper(t, e, s, func(e hostserver.Exit) { exited <- e })
	enginetest.WaitReady(t, e, s)
	if err := e.Stop(t.Context(), s.ProjectID, s.Name); err != nil {
		t.Fatalf("stop: %v", err)
	}
	enginetest.WaitExit(t, exited)
	if last := workloadlog.Last(func(emit func(workloadlog.Line) error) error {
		return e.Logs(t.Context(), s.ProjectID, s.Name, "", false, emit)
	}); last == "" {
		t.Error("expected log lines from serving process, got none")
	}

	crashed := crashedService(enginetest.FreePort(t))
	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestServingProcessE2E_CrashHelper$")
	helper.Env = append(os.Environ(), "PIPER_SERVING_E2E_DIR="+dir, "PIPER_SERVING_E2E_CRASH_PORT="+strconv.Itoa(crashed.Port))
	if out, err := helper.CombinedOutput(); err != nil {
		t.Fatalf("crash helper: %v\n%s", err, out)
	}
	next := hostprocess.New(dir)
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
