// Package runner provides the common logic for executing piper tasks.
//
// Both long-running workers and K8s one-shot agents use this package.
// The only difference is how they receive a task — the execution logic is identical.
//
//	receive task → download inputs → run command → upload outputs → report
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/executor"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/srcfetch"
	"github.com/loykin/piper/internal/storage"
)

// Config holds Runner configuration.
type Config struct {
	// Access is the task file's store access (task.Access, planned by
	// internal/access). StorageURL is required; its scheme selects the
	// backend (s3://, file://, http://, https://).
	Access proto.Access

	// OutputDir and InputDir are the step roots (--output-dir,
	// --input-dir): a step's workspace is
	// objectkey.StepWorkspace(OutputDir, p, run, step), its inputs are
	// staged at the same layout under InputDir. Both required.
	OutputDir string
	InputDir  string

	// Git auth for source: git steps
	GitToken string
	GitUser  string
}

// Runner executes a single task.
type Runner struct {
	cfg   Config
	store storage.Store
	// cleanWorkdir is true when artifacts are stored remotely and local dirs are transient.
	cleanWorkdir bool
}

// New creates a Runner.
func New(cfg Config) (*Runner, error) {
	if cfg.OutputDir == "" || cfg.InputDir == "" {
		return nil, fmt.Errorf("agent: --output-dir and --input-dir are required")
	}

	r := &Runner{
		cfg: cfg,
	}

	if cfg.Access.StorageURL == "" {
		return nil, fmt.Errorf("artifact store: the task file has no storage access")
	}
	st, err := storage.Open(cfg.Access.StorageURL, cfg.Access.Token)
	if err != nil {
		return nil, fmt.Errorf("artifact store: %w", err)
	}
	r.store = st
	// Local work dirs are transient when the store is remote (S3, HTTP).
	// With a LocalStore on the same host, run TTL / run delete removes them.
	_, isLocal := st.(*storage.LocalStore)
	r.cleanWorkdir = !isLocal

	return r, nil
}

// Run executes a task and returns the TaskResult.
// The caller is responsible for reporting the result (HTTP or result file).
func (r *Runner) Run(ctx context.Context, task *proto.Task) proto.TaskResult {
	startedAt := time.Now()

	var step pipeline.Step
	if err := json.Unmarshal(task.Step, &step); err != nil {
		return r.failedResult(task, fmt.Errorf("unmarshal step: %w", err), startedAt)
	}

	if err := checkTaskNames(task, step.Name); err != nil {
		return r.failedResult(task, err, startedAt)
	}
	// An attempt starts from an empty workspace. Cleared here, not only when an
	// attempt ends: a killed one never gets that far.
	if err := r.cleanLocalWorkdir(task, step.Name); err != nil {
		return r.failedResult(task, fmt.Errorf("clear step workspace: %w", err), startedAt)
	}
	stepOutputDir := r.workspace(task, step.Name)
	if err := os.MkdirAll(stepOutputDir, 0755); err != nil {
		return r.failedResult(task, err, startedAt)
	}

	// When using a remote store, local dirs are transient staging areas only.
	// Registered before the logFile defer so it executes after logFile.Close() (LIFO).
	if r.cleanWorkdir {
		defer func() { _ = r.cleanLocalWorkdir(task, step.Name) }()
	}

	// Download input artifacts from the store
	if len(step.Inputs) > 0 {
		if err := r.downloadInputs(ctx, task, step.Name, step.Inputs); err != nil {
			slog.Error("download inputs failed", "task_id", task.ID, "err", err)
			return r.failedResult(task, err, startedAt)
		}
	}

	// Local log file (fallback)
	logFile := openLogFile(stepOutputDir, step.Name)
	if logFile != nil {
		defer func() { _ = logFile.Close() }()
	}

	// The local log file gets the same redaction the server applies to the
	// streamed lines: credential values injected into the step's env must
	// not land on disk in plain text.
	logger := newLineLogger(logFile, logsink.ValuesFromEnv(task.Env))

	// Execute the command. execDir is the directory the command's process
	// actually ran in — for a git/s3/http-sourced step this is the fetch/
	// checkout directory, not stepOutputDir. A relative-path write lands
	// there, but $PIPER_OUTPUT_DIR (set to stepOutputDir unconditionally,
	// see ExecConfig.Env) always still points at stepOutputDir regardless of
	// cwd — and docs/playbooks/backend/pipelines.md documents stepOutputDir as the
	// canonical, unconditional root for outputs[].path. So both locations
	// are legitimate depending on how the step's command was written;
	// readFinalMetrics/uploadOutputs check stepOutputDir first (the
	// documented contract) and fall back to execDir only when the file
	// isn't there, rather than picking just one root and silently breaking
	// the other convention.
	execDir, execErr := r.execute(ctx, &step, task, stepOutputDir, logger)
	if execDir == "" {
		execDir = stepOutputDir
	}

	// Upload output artifacts to the store (on success)
	if execErr == nil && len(step.Outputs) > 0 {
		if err := r.uploadOutputs(ctx, task, step.Name, stepOutputDir, execDir, step.Outputs); err != nil {
			slog.Error("upload outputs failed", "task_id", task.ID, "err", err)
			execErr = err
		}
	}

	if execErr != nil {
		return r.failedResult(task, execErr, startedAt)
	}
	result := r.doneResult(task, startedAt)
	result.Metrics = readFinalMetrics(task.RunID, step.Name, stepOutputDir, execDir)
	return result
}

// resolveOutputPath finds rel under stepOutputDir first — the documented,
// unconditional root for outputs[].path and where $PIPER_OUTPUT_DIR always
// points regardless of cwd (docs/playbooks/backend/pipelines.md) — and falls back to
// execDir (the source-fetched step's actual cwd, which a relative-path
// write like `> out.txt` with no explicit $PIPER_OUTPUT_DIR lands in)
// only when it isn't there. If rel exists under both, stepOutputDir always
// wins and the ambiguity is logged rather than silently picking one.
func resolveOutputPath(runID, stepName, stepOutputDir, execDir, rel string) string {
	primary := filepath.Join(stepOutputDir, rel)
	if execDir == "" || execDir == stepOutputDir {
		return primary
	}
	fallback := filepath.Join(execDir, rel)
	_, primaryErr := os.Stat(primary)
	_, fallbackErr := os.Stat(fallback)
	switch {
	case primaryErr == nil && fallbackErr == nil:
		slog.Warn("output found in both stepOutputDir and the source fetch dir; using stepOutputDir",
			"run_id", runID, "step", stepName, "path", rel, "stepOutputDir", primary, "fetchDir", fallback)
		return primary
	case primaryErr != nil && fallbackErr == nil:
		return fallback
	default:
		return primary
	}
}

func readFinalMetrics(runID, stepName, stepOutputDir, execDir string) map[string]float64 {
	path := resolveOutputPath(runID, stepName, stepOutputDir, execDir, ".metrics.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var vals map[string]float64
	if err := json.Unmarshal(data, &vals); err != nil || len(vals) == 0 {
		slog.Warn("metrics.json parse failed or empty", "run_id", runID, "step", stepName, "err", err)
		return nil
	}
	return vals
}

// ─── Execution ────────────────────────────────────────────────────────────────

func (r *Runner) execute(
	ctx context.Context,
	step *pipeline.Step,
	task *proto.Task,
	outputDir string,
	logger *lineLogger,
) (string, error) {
	// io.Writer that intercepts stdout/stderr line by line
	stdoutW := &lineWriter{stream: logsink.StreamStdout, logger: logger, tee: os.Stdout}
	stderrW := &lineWriter{stream: logsink.StreamStderr, logger: logger, tee: os.Stderr}

	cfg := executor.ExecConfig{
		// Steps without a fetched source must run inside their own isolated
		// per-run/per-step workspace — not whatever directory the agent
		// process happened to be launched in. A source-fetched step's Executor reassigns its own effective
		// workDir away from this (see Executor.Execute's returned dir); the
		// caller (Run) reads metrics/outputs back from that returned dir,
		// not from this field.
		WorkDir:     outputDir,
		SourceDir:   filepath.Join(outputDir, "_source"),
		InputDir:    r.inputDir(task, step.Name),
		OutputDir:   outputDir,
		RunID:       task.RunID,
		StepName:    step.Name,
		Params:      proto.MergeParams(step.Params, task.RunParams),
		Stdout:      stdoutW,
		Stderr:      stderrW,
		Vars:        task.Vars,
		ResolvedEnv: append([]string(nil), task.Env...),
		GPUs:        stepGPUs(step),
		SourceCfg: srcfetch.Config{
			GitToken: r.cfg.GitToken,
			GitUser:  r.cfg.GitUser,
			Store:    r.store,
			Snapshot: task.SourceSnapshot,
		},
	}

	execDir, err := executor.New(step).Execute(ctx, step, cfg)
	stdoutW.Close()
	stderrW.Close()
	return execDir, err
}

// lineWriter writes complete lines locally while teeing stdout/stderr to the
// parent worker process, which owns remote log delivery.
type lineWriter struct {
	stream string
	logger *lineLogger
	tee    io.Writer
	buf    []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := string(w.buf[:idx])
		w.buf = w.buf[idx+1:]
		_, _ = fmt.Fprintln(w.tee, line)
		w.logger.append(w.stream, line)
	}
	return len(p), nil
}

func (w *lineWriter) Close() {
	if len(w.buf) == 0 {
		return
	}
	line := string(w.buf)
	w.buf = nil
	_, _ = fmt.Fprintln(w.tee, line)
	w.logger.append(w.stream, line)
}

type lineLogger struct {
	mu      sync.Mutex
	file    *os.File
	secrets []string
}

func newLineLogger(file *os.File, secrets []string) *lineLogger {
	return &lineLogger{file: file, secrets: secrets}
}

func (l *lineLogger) append(stream, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_, _ = fmt.Fprintf(l.file, "[%s] %s\n", stream, redact.Values(line, l.secrets))
	}
}

// ─── Reporting ────────────────────────────────────────────────────────────────

func (r *Runner) doneResult(task *proto.Task, startedAt time.Time) proto.TaskResult {
	return proto.TaskResult{
		ProjectID: task.ProjectID,
		TaskID:    task.ID,
		RuntimeID: task.RuntimeID,
		Status:    proto.TaskStatusDone,
		StartedAt: startedAt,
		EndedAt:   time.Now(),
		Attempt:   task.Attempt,
	}
}

func (r *Runner) failedResult(task *proto.Task, err error, startedAt time.Time) proto.TaskResult {
	slog.Error("task failed", "task_id", task.ID, "err", err)
	return proto.TaskResult{
		ProjectID: task.ProjectID,
		TaskID:    task.ID,
		RuntimeID: task.RuntimeID,
		Status:    proto.TaskStatusFailed,
		Error:     err.Error(),
		StartedAt: startedAt,
		EndedAt:   time.Now(),
		Attempt:   task.Attempt,
	}
}

// ─── Artifact transfer ────────────────────────────────────────────────────────

// checkTaskNames rejects a task whose project, run or step is not one
// path-safe name, before any key or path is built from it. The server builds
// these; a bad one is a broken task, reported as a failed step.
func checkTaskNames(task *proto.Task, stepName string) error {
	for _, s := range []string{task.ProjectID, task.RunID, stepName} {
		if err := objectkey.CheckSegment(s); err != nil {
			return fmt.Errorf("task %s: %w", task.ID, err)
		}
	}
	return nil
}

// workspace is the step's output directory:
// OutputDir/projects/<p>/runs/<run>/<step> (OutputDir is the server's
// OutputDir/work on baremetal).
func (r *Runner) workspace(task *proto.Task, stepName string) string {
	return objectkey.StepWorkspace(r.cfg.OutputDir, task.ProjectID, task.RunID, stepName)
}

// inputDir is the step's input staging directory, the same layout under
// InputDir.
func (r *Runner) inputDir(task *proto.Task, stepName string) string {
	return objectkey.StepWorkspace(r.cfg.InputDir, task.ProjectID, task.RunID, stepName)
}

// cleanLocalWorkdir removes the step's local output and input staging dirs
// (one directory on baremetal).
func (r *Runner) cleanLocalWorkdir(task *proto.Task, stepName string) error {
	return errors.Join(os.RemoveAll(r.workspace(task, stepName)), os.RemoveAll(r.inputDir(task, stepName)))
}

// downloadInputs downloads step input artifacts from the store to the local filesystem.
// Store key: objectkey.Artifact(p, run, fromStep, artifactName) + "/…"
// Local:     inputDir(task, stepName)/{artifactName}/…
func (r *Runner) downloadInputs(ctx context.Context, task *proto.Task, stepName string, inputs []pipeline.Artifact) error {
	for _, art := range inputs {
		if art.From == "" {
			continue
		}
		parts := strings.SplitN(art.From, "/", 2)
		if len(parts) != 2 {
			return fmt.Errorf("artifact %q: invalid from %q (expected stepName/artifactName)", art.Name, art.From)
		}
		fromStep, fromArtifact := parts[0], parts[1]
		for _, s := range []string{fromStep, fromArtifact, art.Name} {
			if err := objectkey.CheckSegment(s); err != nil {
				return fmt.Errorf("artifact %q: %w", art.Name, err)
			}
		}
		prefix := objectkey.Artifact(task.ProjectID, task.RunID, fromStep, fromArtifact)
		destDir := filepath.Join(r.inputDir(task, stepName), art.Name)

		if err := storage.DownloadDir(ctx, r.store, prefix+"/", destDir); err != nil {
			return fmt.Errorf("download %q: %w", art.Name, err)
		}
		slog.Info("artifact downloaded", "name", art.Name, "prefix", prefix)
	}
	return nil
}

// uploadOutputs uploads step output artifacts to the store.
// Local:      resolveOutputPath(stepOutputDir, execDir, artifact.Path) — see
//
//	its doc comment for the stepOutputDir-first, execDir-fallback rule.
//
// Store key:  objectkey.Artifact(p, run, stepName, artifactName) + "/…"
func (r *Runner) uploadOutputs(ctx context.Context, task *proto.Task, stepName, stepOutputDir, execDir string, outputs []pipeline.Artifact) error {
	for _, art := range outputs {
		if art.Path == "" {
			continue
		}
		if err := objectkey.CheckSegment(art.Name); err != nil {
			return fmt.Errorf("output %q: %w", art.Name, err)
		}
		localPath := resolveOutputPath(task.RunID, stepName, stepOutputDir, execDir, art.Path)
		prefix := objectkey.Artifact(task.ProjectID, task.RunID, stepName, art.Name)

		if err := storage.UploadPath(ctx, r.store, localPath, prefix); err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("upload %q: step did not produce %s in its output directory — outputs[].path is relative to the step's own output dir, and `run.command` execs directly (no shell): redirection/pipes/&& are only interpreted if you wrap them as [\"sh\", \"-c\", \"...\"]: %w", art.Name, art.Path, err)
			}
			return fmt.Errorf("upload %q: %w", art.Name, err)
		}
		slog.Info("artifact uploaded", "name", art.Name, "prefix", prefix)
	}
	return nil
}

// ─── Utilities ────────────────────────────────────────────────────────────────

// stepGPUs returns the CUDA_VISIBLE_DEVICES value for a step.
// For baremetal/docker steps, driver.process.gpus holds explicit device IDs (e.g. "0,1").
// driver.resources.gpu is a quantity hint for schedulers (K8s resource requests), not a device selector.
func stepGPUs(step *pipeline.Step) string {
	if step.Driver.Process != nil && step.Driver.Process.GPUs != "" {
		return step.Driver.Process.GPUs
	}
	return ""
}

func openLogFile(outputDir, stepName string) *os.File {
	path := filepath.Join(outputDir, stepName+".log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil
	}
	return f
}
