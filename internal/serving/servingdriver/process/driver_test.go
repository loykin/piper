package process

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	servingdriver "github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/serving/servingdriver/drivertest"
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

func TestDeployValidationStopsSink(t *testing.T) {
	sink := &countingSink{}
	d := newDriver(t, t.TempDir())
	if _, err := d.Deploy(context.Background(), servingdriver.DeployRequest{LogSink: sink}); err == nil {
		t.Fatal("expected validation error")
	}
	if sink.stops != 1 {
		t.Fatalf("sink stopped %d times, want 1", sink.stops)
	}
}

type countingSink struct{ stops int }

func (*countingSink) Append(string, string, string, string, time.Time) {}
func (s *countingSink) Stop()                                          { s.stops++ }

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
