package process

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	servingdriver "github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/serving/servingdriver/drivertest"
	"github.com/loykin/piper/internal/workloadlog"
)

func TestProcessDriverContract(t *testing.T) {
	drivertest.RunContract(t, func() servingdriver.Driver {
		return newDriver(t, t.TempDir())
	})
}

func TestProcessRecoverableContract(t *testing.T) {
	drivertest.RunRecoverableContract(t, func() interface {
		servingdriver.Driver
		servingdriver.Recoverable
	} {
		return newDriver(t, t.TempDir())
	})
}

func newDriver(t *testing.T, dir string) *Driver {
	t.Helper()
	d, err := New(Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestNewRequiresDir(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("New without Dir succeeded; the PID directory must come from the installation")
	}
}

// Two installations on one host have different data dirs, so neither driver
// recovers (adopts) the other's services.
func TestRecoverIgnoresAnotherInstallationsDir(t *testing.T) {
	installA := newDriver(t, filepath.Join(t.TempDir(), "serving-processes"))
	installB := newDriver(t, filepath.Join(t.TempDir(), "serving-processes"))
	meta := processMeta{ProjectID: "default", Name: "iris-svc", RuntimeName: "default__iris-svc", Port: 18081}
	if err := installA.writeMeta(meta.RuntimeName, meta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installA.pidFile(meta.RuntimeName), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}

	var seen []servingdriver.RecoveredHandle
	if err := installB.Recover(context.Background(), func(h servingdriver.RecoveredHandle) func(string) {
		seen = append(seen, h)
		return func(string) {}
	}, func(h servingdriver.RecoveredHandle, _ string) {
		seen = append(seen, h)
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 0 {
		t.Fatalf("installation B saw installation A's services: %#v", seen)
	}
	if _, err := os.Stat(installA.metaFile(meta.RuntimeName)); err != nil {
		t.Fatalf("installation A's meta file was touched by B's Recover: %v", err)
	}
}

var _ servingdriver.Driver = (*Driver)(nil)
var _ servingdriver.Recoverable = (*Driver)(nil)

func TestRecoverReportsTerminalWithoutRegisteringRecovered(t *testing.T) {
	d := newDriver(t, t.TempDir())
	meta := processMeta{ProjectID: "project-a", Name: "demo", RuntimeName: "project-a__demo", Port: 18080}
	if err := d.writeMeta(meta.RuntimeName, meta); err != nil {
		t.Fatal(err)
	}
	var recovered bool
	var terminal servingdriver.RecoveredHandle
	var status string
	if err := d.Recover(context.Background(), func(servingdriver.RecoveredHandle) func(string) {
		recovered = true
		return func(string) {}
	}, func(handle servingdriver.RecoveredHandle, got string) {
		terminal, status = handle, got
	}); err != nil {
		t.Fatal(err)
	}
	if recovered {
		t.Fatal("terminal process was reported as recovered")
	}
	if terminal.RuntimeName != meta.RuntimeName || terminal.Name != meta.Name {
		t.Fatalf("terminal handle = %#v", terminal)
	}
	if status != serving.StatusStopped {
		t.Fatalf("status = %q, want %q", status, serving.StatusStopped)
	}
}

// waitFor polls until ok.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return info.Size()
}

// A service that exits hands over its last line; its log stays until it is
// deployed again, which starts a fresh one, or deleted.
func TestLogOfAService(t *testing.T) {
	d := newDriver(t, t.TempDir())
	deploy := func(script string) (status, lastLine string) {
		type exit struct{ status, lastLine string }
		exits := make(chan exit, 1)
		if _, err := d.Deploy(t.Context(), servingdriver.DeployRequest{
			ProjectID: "p", Name: "s", RuntimeName: "p__s", Port: 18080, Command: []string{"sh", "-c", script},
			OnExit: func(status, lastLine string) { exits <- exit{status, lastLine} },
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-exits:
			return e.status, e.lastLine
		case <-time.After(15 * time.Second):
			t.Fatal("the service did not exit")
			return "", ""
		}
	}
	logged := func() []string {
		var lines []string
		if err := d.Logs(t.Context(), "p__s", "", true, func(l workloadlog.Line) error {
			lines = append(lines, l.Text)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return lines
	}
	if status, last := deploy("echo one; echo no such module >&2; exit 3"); status != serving.StatusFailed || last != "no such module" {
		t.Fatalf("exit = %q %q", status, last)
	}
	if got := logged(); !slices.Equal(got, []string{"one", "no such module"}) {
		t.Fatalf("log = %q", got)
	}
	deploy("echo again; exit 3")
	if got := logged(); !slices.Equal(got, []string{"again"}) {
		t.Fatalf("log after the second deploy = %q", got)
	}
	if err := d.RemoveLog("p__s"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(d.dir, "*.log*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// The process goes on at the new end of a file that was cut under it.
func TestLogFileStaysUnderItsLimit(t *testing.T) {
	d := newDriver(t, t.TempDir())
	if _, err := d.Deploy(t.Context(), servingdriver.DeployRequest{
		ProjectID: "p", Name: "s", RuntimeName: "p__s", Port: 18080,
		Command: []string{"sh", "-c", "yes 0123456789 | head -c 11000000; while :; do echo alive; sleep 0.1; done"},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Stop(context.Background(), "p__s") })
	file := d.logFile("p__s")
	waitFor(t, "the cut", func() bool { return fileSize(file+".1") > 1<<20 })
	waitFor(t, "lines after the cut", func() bool { return fileSize(file) > 0 })
	if n := fileSize(file); n > 1<<20 {
		t.Fatalf("the file has %d bytes after the cut", n)
	}
}

// A file that grew while Piper was down is cut when it finds the service again.
func TestRecoverCutsTheLog(t *testing.T) {
	d := newDriver(t, t.TempDir())
	meta := processMeta{ProjectID: "p", Name: "s", RuntimeName: "p__s", Port: 18080}
	if err := d.writeMeta(meta.RuntimeName, meta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.logFile(meta.RuntimeName), bytes.Repeat([]byte("0123456789\n"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.Recover(t.Context(), func(servingdriver.RecoveredHandle) func(string) { return func(string) {} }, func(servingdriver.RecoveredHandle, string) {}); err != nil {
		t.Fatal(err)
	}
	if n := fileSize(d.logFile(meta.RuntimeName)); n != 0 {
		t.Fatalf("the file has %d bytes", n)
	}
}

// A host process needs nothing from the driver blocks and serves the host
// folder itself.
func TestValidateSpecAndModelDir(t *testing.T) {
	d, err := New(Config{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateSpec(manifest.DriverSpec{}); err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateSpec(manifest.DriverSpec{Placement: manifest.PlacementSpec{Runtime: "docker"}}); err == nil {
		t.Fatal("docker placement accepted")
	}
	if got := d.ModelDir("/host/model"); got != "/host/model" {
		t.Fatalf("ModelDir = %q, want the host folder", got)
	}
}
