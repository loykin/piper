package process

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/loykin/piper/internal/manifest"
	processinfra "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/processlog"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

type Config struct {
	// Dir holds the driver's PID, meta and log files. It belongs to the
	// installation (a directory under server.data_dir, chosen by the
	// composition root) so that installations on one host, and test runs,
	// never adopt each other's services. Required.
	Dir string
}

type processMeta struct {
	ProjectID   string `json:"project_id"`
	Name        string `json:"name"`
	RuntimeName string `json:"runtime_name"`
	Port        int    `json:"port"`
}

type Driver struct {
	supervisor *processinfra.ProcessSupervisor
	dir        string
}

func New(cfg Config) (*Driver, error) {
	if cfg.Dir == "" {
		return nil, fmt.Errorf("serving process: Dir is required")
	}
	return &Driver{
		supervisor: processinfra.NewProcessSupervisor(),
		dir:        cfg.Dir,
	}, nil
}

// ValidateSpec accepts a service placed on baremetal: a host process needs
// nothing from the manifest's driver blocks.
func (d *Driver) ValidateSpec(spec manifest.DriverSpec) error {
	return manifest.ValidateRuntimePlacement(spec.Placement, manifest.RuntimeBaremetal)
}

// ModelDir is the host folder itself.
func (d *Driver) ModelDir(hostDir string) string { return hostDir }

func (d *Driver) Deploy(_ context.Context, req servingdriver.DeployRequest) (string, error) {
	if req.RuntimeName == "" {
		return "", fmt.Errorf("serving process: runtime name is required")
	}
	if len(req.Command) == 0 {
		return "", fmt.Errorf("serving process: command is required")
	}
	if req.Port == 0 {
		return "", fmt.Errorf("serving process: port is required")
	}

	meta := processMeta{ProjectID: req.ProjectID, Name: req.Name, RuntimeName: req.RuntimeName, Port: req.Port}
	if err := d.writeMeta(req.RuntimeName, meta); err != nil {
		return "", fmt.Errorf("write serving process meta for %q: %w", req.Name, err)
	}
	metaPath := d.metaFile(req.RuntimeName)
	logFile := d.logFile(req.RuntimeName)
	if err := processlog.Reset(logFile); err != nil {
		_ = os.Remove(metaPath)
		return "", fmt.Errorf("empty serving log for %q: %w", req.Name, err)
	}
	stopLimit := processlog.KeepUnderLimit(logFile)

	_, endpoint, err := d.supervisor.Start(processinfra.ProcessSpec{
		Name:       req.RuntimeName,
		Command:    req.Command,
		Env:        req.Env,
		Port:       req.Port,
		HealthPath: req.HealthPath,
		GPUs:       req.GPUs,
		LogFile:    logFile,
		PIDFile:    d.pidFile(req.RuntimeName),
	}, func(status string) {
		_ = os.Remove(metaPath)
		stopLimit()
		if req.OnExit != nil {
			last := ""
			if status == serving.StatusFailed {
				last = workloadlog.Last(func(emit func(workloadlog.Line) error) error {
					return processlog.Read(context.Background(), logFile, "", nil, emit)
				})
			}
			req.OnExit(status, last)
		}
	})
	if err != nil {
		_ = os.Remove(metaPath)
		stopLimit()
		return "", err
	}
	return endpoint, nil
}

func (d *Driver) Recover(_ context.Context, onRecovered func(servingdriver.RecoveredHandle) func(string), onTerminal func(servingdriver.RecoveredHandle, string)) error {
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		metaPath := filepath.Join(d.dir, entry.Name())
		data, err := os.ReadFile(metaPath)
		if err != nil {
			_ = os.Remove(metaPath)
			continue
		}
		var meta processMeta
		if err := json.Unmarshal(data, &meta); err != nil || meta.RuntimeName == "" || meta.Name == "" {
			_ = os.Remove(metaPath)
			continue
		}
		handle := servingdriver.RecoveredHandle{ProjectID: meta.ProjectID, Name: meta.Name, RuntimeName: meta.RuntimeName, Port: meta.Port}
		var onExit func(string)
		onExitReady := make(chan struct{})
		stopLimit := processlog.KeepUnderLimit(d.logFile(meta.RuntimeName))
		_, running, recoverErr := d.supervisor.Recover(processinfra.ProcessSpec{
			Name: meta.RuntimeName, Port: meta.Port, PIDFile: d.pidFile(meta.RuntimeName),
		}, func(status string) {
			_ = os.Remove(metaPath)
			stopLimit()
			<-onExitReady
			if onExit != nil {
				onExit(status)
			}
		})
		if recoverErr != nil || !running {
			_ = os.Remove(metaPath)
			stopLimit()
			close(onExitReady)
			onTerminal(handle, serving.StatusStopped)
			continue
		}
		onExit = onRecovered(handle)
		close(onExitReady)
	}
	return nil
}

func (d *Driver) Stop(_ context.Context, runtimeName string) error {
	return d.supervisor.Stop(runtimeName)
}

// Logs reads the service's log file.
func (d *Driver) Logs(ctx context.Context, runtimeName, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	var running func() bool
	if follow {
		running = d.supervisor.Running(runtimeName)
	}
	return processlog.Read(ctx, d.logFile(runtimeName), cursor, running, emit)
}

// RemoveLog deletes the service's log file.
func (d *Driver) RemoveLog(runtimeName string) error {
	return processlog.Remove(d.logFile(runtimeName))
}

func (d *Driver) pidFile(runtimeName string) string {
	return filepath.Join(d.dir, runtimeName+".pid")
}

func (d *Driver) logFile(runtimeName string) string {
	return filepath.Join(d.dir, runtimeName+".log")
}

func (d *Driver) metaFile(runtimeName string) string {
	return filepath.Join(d.dir, runtimeName+".meta.json")
}

func (d *Driver) writeMeta(runtimeName string, meta processMeta) error {
	if err := os.MkdirAll(d.dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(d.metaFile(runtimeName), data, 0o644)
}
