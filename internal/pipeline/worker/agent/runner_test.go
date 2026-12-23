package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
)

func makeTask(t *testing.T, step pipeline.Step) *proto.Task {
	return makeTaskWithRunID(t, step, "run-test")
}

func makeTaskWithRunID(t *testing.T, step pipeline.Step, runID string) *proto.Task {
	t.Helper()
	b, err := json.Marshal(step)
	if err != nil {
		t.Fatal(err)
	}
	return &proto.Task{ProjectID: "project-a", ID: runID + ":" + step.Name, RunID: runID, StepName: step.Name, Step: b}
}

func TestNew_requiresStorageAccessAndRoots(t *testing.T) {
	dir := t.TempDir()
	if r, err := agent.New(agent.Config{OutputDir: dir, InputDir: dir}); err == nil {
		t.Fatalf("New() = %v, nil; want an error without store access", r)
	}
	if r, err := agent.New(agent.Config{Access: proto.Access{StorageURL: "file://" + t.TempDir()}}); err == nil {
		t.Fatalf("New() = %v, nil; want an error without the step roots", r)
	}
	r, err := agent.New(agent.Config{Access: proto.Access{StorageURL: "file://" + t.TempDir()}, OutputDir: dir, InputDir: dir})
	if err != nil || r == nil {
		t.Fatalf("New() = %v, %v", r, err)
	}
}

// newRunner is a Runner with OutputDir out and a file store in a temp dir.
func newRunner(t *testing.T, out string) *agent.Runner {
	t.Helper()
	r, err := agent.New(agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// stepDir is the step workspace the agent uses for makeTask tasks.
func stepDir(out, runID, step string) string {
	return filepath.Join(out, "projects", "project-a", "runs", runID, step)
}

// storeKey is the local file of an artifact object in a file store.
func storeKey(store, runID, step, artifact, file string) string {
	return filepath.Join(store, "projects", "project-a", "runs", runID, step, artifact, file)
}

func TestRun_successReturnsResultWithoutMasterConnection(t *testing.T) {
	r := newRunner(t, t.TempDir())
	result := r.Run(context.Background(), makeTask(t, pipeline.Step{Name: "echo", Run: pipeline.Run{Command: []string{"echo", "ok"}}}))
	if result.Status != proto.TaskStatusDone || result.ProjectID != "project-a" {
		t.Fatalf("result = %+v", result)
	}
}

func TestRun_createsOutputDirectory(t *testing.T) {
	out := t.TempDir()
	r := newRunner(t, out)
	r.Run(context.Background(), makeTask(t, pipeline.Step{Name: "mkdir", Run: pipeline.Run{Command: []string{"echo", "ok"}}}))
	if _, err := os.Stat(stepDir(out, "run-test", "mkdir")); err != nil {
		t.Fatal(err)
	}
}

func TestRun_failureReturnedLocally(t *testing.T) {
	r := newRunner(t, t.TempDir())
	result := r.Run(context.Background(), makeTask(t, pipeline.Step{Name: "fail", Run: pipeline.Run{Command: []string{"__missing_command__"}}}))
	if result.Status != proto.TaskStatusFailed {
		t.Fatalf("status = %q", result.Status)
	}
}

func TestRun_includesFinalMetricsInResult(t *testing.T) {
	r := newRunner(t, t.TempDir())
	task := makeTask(t, pipeline.Step{Name: "train", Run: pipeline.Run{Command: []string{"sh", "-c", `echo '{"accuracy":0.94}' > "$PIPER_OUTPUT_DIR/.metrics.json"`}}})
	result := r.Run(context.Background(), task)
	if got := result.Metrics["accuracy"]; got != 0.94 {
		t.Fatalf("accuracy = %v", got)
	}
}

// The agent never builds a Python environment; a step that wants one creates
// it in its own prepare (the editor's templates do that visibly).
func TestRun_agentDoesNotManagePythonEnv(t *testing.T) {
	out := t.TempDir()
	r := newRunner(t, out)
	step := pipeline.Step{
		Name: "shell",
		Run: pipeline.Run{
			Prepare: [][]string{{"true"}},
			Command: []string{"sh", "-c", `printf "%s" "${PIPER_PYTHON_BIN:-}" > "$PIPER_OUTPUT_DIR/python-bin.txt"`},
		},
	}

	result := r.Run(context.Background(), makeTask(t, step))
	if result.Status != proto.TaskStatusDone {
		t.Fatalf("status = %q, error = %s", result.Status, result.Error)
	}

	stepOut := stepDir(out, "run-test", "shell")
	if got := readFile(t, filepath.Join(stepOut, "python-bin.txt")); got != "" {
		t.Fatalf("PIPER_PYTHON_BIN = %q, want empty", got)
	}
	if _, err := os.Stat(filepath.Join(stepOut, ".task-venv")); !os.IsNotExist(err) {
		t.Fatalf("agent must not create a task venv: %v", err)
	}
}

func TestRun_failedStepOmitsFinalMetrics(t *testing.T) {
	r := newRunner(t, t.TempDir())
	task := makeTask(t, pipeline.Step{Name: "fail", Run: pipeline.Run{Command: []string{"sh", "-c", `echo '{"x":1}' > "$PIPER_OUTPUT_DIR/.metrics.json"; exit 1`}}})
	result := r.Run(context.Background(), task)
	if len(result.Metrics) != 0 {
		t.Fatalf("failed result metrics = %v", result.Metrics)
	}
}

// TestRun_commandCwdMatchesWorkspaceOutputDir guards against regressing to a
// bug where a Command step without a fetched source ran with
// cwd "." — the agent process's own launch directory — instead of its
// isolated per-run/per-step workspace. A relative "outputs:" path is only
// found by uploadOutputs when the step's command actually wrote it into that
// same workspace directory.
func TestRun_commandCwdMatchesWorkspaceOutputDir(t *testing.T) {
	out := t.TempDir()
	store := t.TempDir()
	r, err := agent.New(agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + store}})
	if err != nil {
		t.Fatal(err)
	}

	step := pipeline.Step{
		Name: "task-1",
		Run:  pipeline.Run{Command: []string{"sh", "-c", "echo model-marker > model.txt"}},
		Outputs: []pipeline.Artifact{
			{Name: "model", Path: "model.txt"},
		},
	}
	task := makeTaskWithRunID(t, step, "run-workdir")

	result := r.Run(context.Background(), task)
	if result.Status != proto.TaskStatusDone {
		t.Fatalf("run failed: %+v", result)
	}

	uploaded := storeKey(store, "run-workdir", "task-1", "model", "model.txt")
	got := readFile(t, uploaded)
	if got != "model-marker\n" {
		t.Fatalf("artifact content = %q", got)
	}
}

// TestRun_gitSourceCommandStep_metricsAndOutputsFoundInFetchDir guards
// against a regression where a Command step with source: git writes
// .metrics.json and its outputs: artifacts into the git checkout directory
// (fetchDir, {stepOutputDir}/_source/{step}) — since that's the command's
// actual cwd — while Run() kept reading metrics/uploading outputs from the
// unchanged stepOutputDir. That mismatch silently dropped every metric
// (readFinalMetrics found nothing, no error) and would fail outputs: upload
// outright ("step did not produce X in its output directory"). Both metrics
// and outputs must be found in the directory the command actually ran in.
func TestRun_gitSourceCommandStep_metricsAndOutputsFoundInFetchDir(t *testing.T) {
	repoDir := initGitRepoWithCommit(t)

	out := t.TempDir()
	store := t.TempDir()
	r, err := agent.New(agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + store}})
	if err != nil {
		t.Fatal(err)
	}

	step := pipeline.Step{
		Name: "task-1",
		Run: pipeline.Run{
			Source: "git",
			Repo:   repoDir,
			Branch: "main",
			Command: []string{"sh", "-c",
				`echo '{"acc": 0.9}' > .metrics.json && echo out-content > out.txt`},
		},
		Outputs: []pipeline.Artifact{
			{Name: "out", Path: "out.txt"},
		},
	}
	task := makeTaskWithRunID(t, step, "run-git")

	result := r.Run(context.Background(), task)
	if result.Status != proto.TaskStatusDone {
		t.Fatalf("run failed: %+v", result)
	}

	if got := result.Metrics["acc"]; got != 0.9 {
		t.Fatalf("metrics[acc] = %v, want 0.9 (result.Metrics = %v)", got, result.Metrics)
	}

	uploaded := storeKey(store, "run-git", "task-1", "out", "out.txt")
	if got := readFile(t, uploaded); got != "out-content\n" {
		t.Fatalf("artifact content = %q", got)
	}
}

// TestRun_gitSourceCommandStep_explicitPiperOutputDirStillWorks guards the
// other documented convention (docs/playbooks/backend/pipelines.md): outputs[].path is
// always relative to stepOutputDir, and $PIPER_OUTPUT_DIR always points
// there regardless of cwd — even for a git-sourced step whose cwd moved to
// the fetch dir. A command that explicitly writes to $PIPER_OUTPUT_DIR must
// still be found; the fetch-dir fallback added for the cwd-relative
// convention (the sibling test above) must not break this one.
func TestRun_gitSourceCommandStep_explicitPiperOutputDirStillWorks(t *testing.T) {
	repoDir := initGitRepoWithCommit(t)

	out := t.TempDir()
	store := t.TempDir()
	r, err := agent.New(agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + store}})
	if err != nil {
		t.Fatal(err)
	}

	step := pipeline.Step{
		Name: "task-1",
		Run: pipeline.Run{
			Source: "git",
			Repo:   repoDir,
			Branch: "main",
			Command: []string{"sh", "-c",
				`echo '{"acc": 0.7}' > "$PIPER_OUTPUT_DIR/.metrics.json" && echo pod-content > "$PIPER_OUTPUT_DIR/out.txt"`},
		},
		Outputs: []pipeline.Artifact{
			{Name: "out", Path: "out.txt"},
		},
	}
	task := makeTaskWithRunID(t, step, "run-git-explicit")

	result := r.Run(context.Background(), task)
	if result.Status != proto.TaskStatusDone {
		t.Fatalf("run failed: %+v", result)
	}

	if got := result.Metrics["acc"]; got != 0.7 {
		t.Fatalf("metrics[acc] = %v, want 0.7 (result.Metrics = %v)", got, result.Metrics)
	}

	uploaded := storeKey(store, "run-git-explicit", "task-1", "out", "out.txt")
	if got := readFile(t, uploaded); got != "pod-content\n" {
		t.Fatalf("artifact content = %q", got)
	}
}

// TestRun_gitSourceCommandStep_bothLocationsPrefersStepOutputDir covers the
// conflict case: a step whose command writes the same output path to both
// stepOutputDir (via $PIPER_OUTPUT_DIR) and the fetch dir (via a bare
// relative path) must resolve deterministically to stepOutputDir — the
// documented, unconditional contract — not whichever the fallback happens
// to find first.
func TestRun_gitSourceCommandStep_bothLocationsPrefersStepOutputDir(t *testing.T) {
	repoDir := initGitRepoWithCommit(t)

	out := t.TempDir()
	store := t.TempDir()
	r, err := agent.New(agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + store}})
	if err != nil {
		t.Fatal(err)
	}

	step := pipeline.Step{
		Name: "task-1",
		Run: pipeline.Run{
			Source: "git",
			Repo:   repoDir,
			Branch: "main",
			Command: []string{"sh", "-c",
				`echo step-output-dir-content > "$PIPER_OUTPUT_DIR/out.txt" && echo fetch-dir-content > out.txt`},
		},
		Outputs: []pipeline.Artifact{
			{Name: "out", Path: "out.txt"},
		},
	}
	task := makeTaskWithRunID(t, step, "run-git-conflict")

	result := r.Run(context.Background(), task)
	if result.Status != proto.TaskStatusDone {
		t.Fatalf("run failed: %+v", result)
	}

	uploaded := storeKey(store, "run-git-conflict", "task-1", "out", "out.txt")
	if got := readFile(t, uploaded); got != "step-output-dir-content\n" {
		t.Fatalf("artifact content = %q, want the stepOutputDir copy to win", got)
	}
}

// TestRun_attemptStartsFromAnEmptyWorkspace runs a step twice in one
// workspace, as a retry does: the second attempt runs the new commit and
// neither sees nor uploads what the first one left.
func TestRun_attemptStartsFromAnEmptyWorkspace(t *testing.T) {
	repoDir := initGitRepoWithCommit(t)
	commit := func(script string) {
		if err := os.WriteFile(filepath.Join(repoDir, "step.sh"), []byte(script), 0644); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoDir, "add", "step.sh")
		runGit(t, repoDir, "commit", "-m", "step")
	}
	out, in, store := t.TempDir(), t.TempDir(), t.TempDir()
	r, err := agent.New(agent.Config{OutputDir: out, InputDir: in, Access: proto.Access{StorageURL: "file://" + store}})
	if err != nil {
		t.Fatal(err)
	}
	task := makeTask(t, pipeline.Step{
		Name:    "train",
		Run:     pipeline.Run{Source: "git", Repo: repoDir, Branch: "main", Command: []string{"sh", "step.sh"}},
		Outputs: []pipeline.Artifact{{Name: "model", Path: "model"}},
	})

	commit(`mkdir -p "$PIPER_OUTPUT_DIR/model" "$PIPER_INPUT_DIR" && touch "$PIPER_OUTPUT_DIR/model/part-2" "$PIPER_INPUT_DIR/stale"; exit 1`)
	if result := r.Run(context.Background(), task); result.Status != proto.TaskStatusFailed {
		t.Fatalf("first attempt = %+v, want failed", result)
	}
	for _, left := range []string{filepath.Join(stepDir(out, "run-test", "train"), "model", "part-2"), filepath.Join(stepDir(in, "run-test", "train"), "stale")} {
		if _, err := os.Stat(left); err != nil {
			t.Fatalf("the first attempt left nothing, so the second proves nothing: %v", err)
		}
	}

	commit(`test ! -e "$PIPER_INPUT_DIR/stale" && mkdir "$PIPER_OUTPUT_DIR/model" && echo new > "$PIPER_OUTPUT_DIR/model/part-1"`)
	if result := r.Run(context.Background(), task); result.Status != proto.TaskStatusDone {
		t.Fatalf("second attempt = %+v, want done", result)
	}
	if got := readFile(t, storeKey(store, "run-test", "train", "model", "part-1")); got != "new\n" {
		t.Fatalf("part-1 = %q", got)
	}
	if _, err := os.Stat(storeKey(store, "run-test", "train", "model", "part-2")); !os.IsNotExist(err) {
		t.Fatalf("the first attempt's part-2 was uploaded: %v", err)
	}
}

func TestRun_workspaceThatCannotBeClearedFailsTheStep(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	out := t.TempDir()
	locked := filepath.Join(stepDir(out, "run-test", "echo"), "locked")
	if err := os.MkdirAll(filepath.Join(locked, "old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })
	result := newRunner(t, out).Run(context.Background(), makeTask(t, pipeline.Step{Name: "echo", Run: pipeline.Run{Command: []string{"echo", "ok"}}}))
	if result.Status != proto.TaskStatusFailed || !strings.Contains(result.Error, "clear step workspace") {
		t.Fatalf("result = %+v, want the failed removal", result)
	}
}

func initGitRepoWithCommit(t *testing.T) string {
	t.Helper()
	repoDir := t.TempDir()
	runGit(t, repoDir, "init", "-b", "main")
	runGit(t, repoDir, "config", "user.email", "test@test")
	runGit(t, repoDir, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("placeholder"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "README.md")
	runGit(t, repoDir, "commit", "-m", "init")
	return repoDir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
