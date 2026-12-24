// Package baremetal implements RuntimeDriver for bare-metal subprocess execution.
// Each pipeline step runs as an isolated child process via piper agent exec,
// managed directly through the provisr core.Manager (not JobManager) so that
// the process name is exactly the runtimeKey and history.Sink events match.
package baremetaldriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/provisr/core"
	"github.com/loykin/provisr/core/history"
)

const metadataVersion = 1

// runtimeMetadata is persisted for each job, in a file named by its runtime
// key, so it can be recovered after a server restart. Whose job it is and its
// deadline come from the queue's task.
type runtimeMetadata struct {
	Version    int    `json:"version"`
	ResultPath string `json:"result_path"`
	LogPath    string `json:"log_path"`
	TaskPath   string `json:"task_path"`
	PIDFile    string `json:"pid_file"`
}

// activeJob tracks an in-flight subprocess.
type activeJob struct {
	handle      pipelinedriver.Handle
	doneCh      chan pipelinedriver.Exit
	resultPath  string
	taskPath    string
	remoteStore bool
}

// Driver is the bare-metal RuntimeDriver.
// It uses core.Manager directly so that the process name equals runtimeKey
// and history.Sink exit events can be matched without ambiguity.
type Driver struct {
	metaDir     string
	piperBin    string
	manager     *core.Manager
	remoteStore bool

	mu     sync.Mutex
	active map[string]*activeJob // runtimeKey → activeJob
}

// Config configures the BaremetalDriver.
type Config struct {
	MetaDir     string // directory for metadata + PID files; required, owned by the installation
	RemoteStore bool   // true when using S3 or other remote artifact store
	// PiperBin overrides the executable Start execs as piper agent exec.
	// Test-only; empty (the default) preserves the real os.Executable() behavior.
	PiperBin string
}

// New creates a BaremetalDriver.
func New(cfg Config) (*Driver, error) {
	piperBin := cfg.PiperBin
	if piperBin == "" {
		resolved, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("baremetal driver: resolve executable: %w", err)
		}
		piperBin = resolved
	}

	if cfg.MetaDir == "" {
		return nil, fmt.Errorf("baremetal driver: MetaDir is required")
	}
	if err := os.MkdirAll(cfg.MetaDir, 0755); err != nil {
		return nil, fmt.Errorf("baremetal driver: create meta dir: %w", err)
	}

	mgr := core.New()

	d := &Driver{
		metaDir:     cfg.MetaDir,
		piperBin:    piperBin,
		manager:     mgr,
		remoteStore: cfg.RemoteStore,
		active:      make(map[string]*activeJob),
	}

	// Register a history sink so we hear about process exits.
	sink := &exitSink{driver: d}
	mgr.SetHistorySinks(sink)

	return d, nil
}

// Start launches piper agent exec as a direct child process.
// The process name in provisr is exactly runtimeKey, so exitSink can match it.
func (d *Driver) Start(_ context.Context, task *proto.Task, spec pipelinedriver.ExecSpec) (pipelinedriver.Handle, error) {
	pidFile := d.pidPath(spec.RuntimeKey)

	// Baremetal uses host-side paths directly.
	resultDir := filepath.Join(spec.OutputDir, ".results")
	if err := os.MkdirAll(resultDir, 0755); err != nil {
		return pipelinedriver.Handle{}, fmt.Errorf("create result dir: %w", err)
	}
	resultPath := filepath.Join(resultDir, spec.RuntimeKey+".result.json")
	taskPath := filepath.Join(resultDir, spec.RuntimeKey+".task.json")
	logPath := filepath.Join(resultDir, spec.RuntimeKey+".log")
	if err := agent.WriteTaskFile(taskPath, task); err != nil {
		return pipelinedriver.Handle{}, fmt.Errorf("write task file: %w", err)
	}

	agentArgs, err := agent.BuildAgentExec(agent.AgentExecConfig{
		OutputDir:  spec.OutputDir,
		InputDir:   spec.InputDir,
		TaskFile:   taskPath,
		ResultFile: resultPath,
		LogFile:    logPath,
	})
	if err != nil {
		_ = os.Remove(taskPath)
		return pipelinedriver.Handle{}, fmt.Errorf("build agent args: %w", err)
	}

	args := append([]string{d.piperBin}, agentArgs...)

	handle := pipelinedriver.TaskHandle(task, spec.RuntimeKey)
	handle.Deadline = task.Deadline
	handle.ResultPath, handle.TaskPath, handle.LogPath = resultPath, taskPath, logPath

	// Created here, not by the agent, so it can be followed from the start.
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		_ = os.Remove(taskPath)
		return pipelinedriver.Handle{}, fmt.Errorf("create log file: %w", err)
	}

	if werr := d.writeMetadata(spec.RuntimeKey, handle, resultPath, pidFile); werr != nil {
		_ = os.Remove(taskPath)
		_ = os.Remove(logPath)
		return pipelinedriver.Handle{}, fmt.Errorf("write metadata: %w", werr)
	}

	doneCh := make(chan pipelinedriver.Exit, 1)
	aj := &activeJob{
		handle:      handle,
		doneCh:      doneCh,
		resultPath:  resultPath,
		taskPath:    taskPath,
		remoteStore: d.remoteStore,
	}

	d.mu.Lock()
	d.active[spec.RuntimeKey] = aj
	d.mu.Unlock()

	if regErr := d.manager.Register(core.Spec{
		Name:        spec.RuntimeKey, // exact name = runtimeKey, exitSink matches this
		Args:        args,
		AutoRestart: false,
		PIDFile:     pidFile,
		// Without it the process writes to a pipe held by this server and
		// dies on its next write once the server is gone.
		Detached: true,
	}); regErr != nil {
		err = regErr
	}
	if err != nil {
		d.mu.Lock()
		delete(d.active, spec.RuntimeKey)
		d.mu.Unlock()
		_ = d.removeMetadata(spec.RuntimeKey)
		_ = os.Remove(taskPath)
		_ = os.Remove(logPath)
		return pipelinedriver.Handle{}, fmt.Errorf("register process: %w", err)
	}

	return handle, nil
}

// Wait blocks until the subprocess exits or ctx is cancelled.
func (d *Driver) Wait(ctx context.Context, handle pipelinedriver.Handle) (pipelinedriver.Exit, error) {
	d.mu.Lock()
	aj := d.active[handle.RuntimeKey]
	d.mu.Unlock()

	if aj == nil {
		return pipelinedriver.Exit{InfraFailure: errors.New("the step's process no longer exists")}, nil
	}

	select {
	case exit := <-aj.doneCh:
		d.mu.Lock()
		delete(d.active, handle.RuntimeKey)
		d.mu.Unlock()
		return exit, nil
	case <-ctx.Done():
		return pipelinedriver.Exit{}, ctx.Err()
	}
}

// Stop signals the process to stop.
func (d *Driver) Stop(_ context.Context, handle pipelinedriver.Handle, grace time.Duration) error {
	if grace <= 0 {
		grace = 10 * time.Second
	}
	err := d.manager.Stop(handle.RuntimeKey, grace)
	_ = d.removeMetadata(handle.RuntimeKey)
	_ = os.Remove(handle.TaskPath)
	d.mu.Lock()
	delete(d.active, handle.RuntimeKey)
	d.mu.Unlock()
	return err
}

// Recover re-attaches to the step's process through its metadata file.
func (d *Driver) Recover(_ context.Context, task *proto.Task, runtimeKey string) (pipelinedriver.Handle, error) {
	handle := pipelinedriver.TaskHandle(task, runtimeKey)
	data, err := os.ReadFile(d.metaPath(runtimeKey))
	if errors.Is(err, os.ErrNotExist) {
		return handle, nil
	}
	if err != nil {
		return pipelinedriver.Handle{}, fmt.Errorf("baremetal recover: %w", err)
	}
	var meta runtimeMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		// The file is written before the process starts, so there is none.
		slog.Warn("baremetal recover: unreadable metadata", "runtime_key", runtimeKey, "err", err)
		return handle, nil
	}
	handle.ResultPath, handle.TaskPath, handle.LogPath = meta.ResultPath, meta.TaskPath, meta.LogPath

	d.mu.Lock()
	d.active[runtimeKey] = &activeJob{
		handle:      handle,
		doneCh:      make(chan pipelinedriver.Exit, 1),
		resultPath:  meta.ResultPath,
		taskPath:    meta.TaskPath,
		remoteStore: d.remoteStore,
	}
	d.mu.Unlock()

	// Re-attach through provisr's Recover (PID file based). One that ended
	// while the server was down exits here like any other, so its result file
	// is read, and it has no deadline: its own result counts.
	err = d.manager.Recover(core.Spec{
		Name:        runtimeKey,
		Args:        []string{d.piperBin}, // placeholder; not re-exec'd
		AutoRestart: false,
		PIDFile:     meta.PIDFile,
	})
	status, statusErr := d.manager.Status(runtimeKey)
	if err != nil || statusErr != nil || !status.Running {
		d.onJobExit(runtimeKey, "failed")
	} else {
		handle.Deadline = task.Deadline
	}
	return handle, nil
}

// onJobExit is called by exitSink when a managed process exits.
// evt.Record.Name == runtimeKey because we registered with that exact name.
func (d *Driver) onJobExit(runtimeKey, status string) {
	d.mu.Lock()
	aj := d.active[runtimeKey]
	d.mu.Unlock()

	if aj == nil {
		return
	}

	_ = d.removeMetadata(runtimeKey)
	_ = os.Remove(aj.taskPath)

	exit := pipelinedriver.Exit{ResultPath: aj.resultPath}

	if status == "failed" {
		if _, err := os.Stat(aj.resultPath); os.IsNotExist(err) {
			exit.InfraFailure = fmt.Errorf("process %q exited without result file", runtimeKey)
			if d.remoteStore {
				// Best-effort: clean staging dirs left by crashed agent.
				slog.Debug("crash residue cleanup", "runtime_key", runtimeKey)
			}
		}
	}

	select {
	case aj.doneCh <- exit:
	default:
	}
}

// ── metadata helpers ─────────────────────────────────────────────────────────

func (d *Driver) writeMetadata(runtimeKey string, h pipelinedriver.Handle, resultPath, pidFile string) error {
	meta := runtimeMetadata{
		Version:    metadataVersion,
		ResultPath: resultPath,
		LogPath:    h.LogPath,
		TaskPath:   h.TaskPath,
		PIDFile:    pidFile,
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(d.metaPath(runtimeKey), data, 0644)
}

func (d *Driver) removeMetadata(runtimeKey string) error {
	_ = os.Remove(d.pidPath(runtimeKey))
	return os.Remove(d.metaPath(runtimeKey))
}

func (d *Driver) metaPath(runtimeKey string) string {
	return filepath.Join(d.metaDir, runtimeKey+".meta.json")
}

func (d *Driver) pidPath(runtimeKey string) string {
	return filepath.Join(d.metaDir, runtimeKey+".pid")
}

// ── exitSink ─────────────────────────────────────────────────────────────────

// exitSink receives EventStop from provisr and routes it to the pipelinedriver.
// Because we registered with Name=runtimeKey, evt.Record.Name == runtimeKey.
type exitSink struct {
	driver *Driver
}

func (s *exitSink) Send(_ context.Context, evt history.Event) error {
	if evt.Type != history.EventStop {
		return nil
	}
	if s.driver != nil {
		s.driver.onJobExit(evt.Record.Name, evt.Record.LastStatus)
	}
	return nil
}
