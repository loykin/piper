package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/workloadlog"
)

// openLog starts the log of task's attempt under out.
func openLog(t *testing.T, out string, task *proto.Task) *agent.StepLog {
	t.Helper()
	l, err := agent.OpenStepLog(out, task)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// runTask runs one attempt as the agent process does: with a log and a Runner of
// its own.
func runTask(t *testing.T, cfg agent.Config, task *proto.Task) proto.TaskResult {
	t.Helper()
	cfg.Log = openLog(t, cfg.OutputDir, task)
	r, err := agent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r.Run(context.Background(), task)
}

func shellTask(t *testing.T, script string, attempt int) *proto.Task {
	t.Helper()
	task := makeTask(t, pipeline.Step{Name: "train", Run: pipeline.Run{Command: []string{"sh", "-c", script}}})
	task.Attempt = attempt
	return task
}

// logLines are the lines in the log file of task's attempt under root, as
// "stream|text".
func logLines(t *testing.T, root string, attempt int) []string {
	t.Helper()
	f, err := os.Open(objectkey.LocalPath(root, objectkey.StepLog("project-a", "run-test", "train", attempt)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var lines []string
	if err := workloadlog.ReadStored(f, func(l workloadlog.Line) error {
		if l.Ts.IsZero() {
			t.Fatalf("no time on %q", l.Text)
		}
		lines = append(lines, l.Stream+"|"+l.Text)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return lines
}

func TestStepLogIsStoredHoweverTheCommandEnds(t *testing.T) {
	out, store := t.TempDir(), t.TempDir()
	cfg := agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + store}}

	if result := runTask(t, cfg, shellTask(t, `echo one; echo; echo two >&2; printf "  no newline"; exit 1`, 1)); result.Status != proto.TaskStatusFailed {
		t.Fatalf("first attempt = %+v", result)
	}
	if result := runTask(t, cfg, shellTask(t, "echo again", 2)); result.Status != proto.TaskStatusDone {
		t.Fatalf("second attempt = %+v", result)
	}
	// The two streams are read apart, so only the order within one is fixed.
	first := map[string][]string{}
	for _, line := range logLines(t, store, 1) {
		stream, text, _ := strings.Cut(line, "|")
		first[stream] = append(first[stream], text)
	}
	if !slices.Equal(first[workloadlog.StreamStdout], []string{"one", "", "  no newline"}) || !slices.Contains(first[workloadlog.StreamStderr], "two") {
		t.Errorf("first attempt's log = %q", first)
	}
	if got := logLines(t, store, 2); len(got) != 1 || got[0] != "stdout|again" {
		t.Errorf("second attempt's log = %q", got)
	}
	for _, attempt := range []int{1, 2} {
		if _, err := os.Stat(objectkey.LocalPath(out, objectkey.StepLog("project-a", "run-test", "train", attempt))); !os.IsNotExist(err) {
			t.Errorf("attempt %d: the local file stays: %v", attempt, err)
		}
	}
}

// A line is masked before it reaches the process's own output, which docker and
// k8s keep, and the stored file. A plain options.env value is no secret: it stays.
func TestStepLogMasksCredentialsInBothPlaces(t *testing.T) {
	const secret = "dummy-qa-value-42"
	own, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = own
	t.Cleanup(func() { os.Stdout = stdout; _ = own.Close() })

	out, store := t.TempDir(), t.TempDir()
	task := shellTask(t, `echo "$LEVEL: value is $TOKEN here"`, 1)
	task.Env = []string{"TOKEN=" + secret}
	var step pipeline.Step
	if err := json.Unmarshal(task.Step, &step); err != nil {
		t.Fatal(err)
	}
	step.Options.Env = []manifest.EnvVar{{Name: "LEVEL", Value: "info"}}
	if task.Step, err = json.Marshal(step); err != nil {
		t.Fatal(err)
	}
	runTask(t, agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "file://" + store}}, task)

	if got := readFile(t, own.Name()); got != "info: value is [REDACTED] here\n" {
		t.Errorf("own output = %q", got)
	}
	if got := logLines(t, store, 1); len(got) != 1 || got[0] != "stdout|info: value is [REDACTED] here" {
		t.Errorf("stored log = %q", got)
	}
}

func TestStepLogThatCannotBeStoredDoesNotFailTheStep(t *testing.T) {
	out := t.TempDir()
	result := runTask(t, agent.Config{OutputDir: out, InputDir: out, Access: proto.Access{StorageURL: "http://127.0.0.1:1/store"}}, shellTask(t, "echo kept", 1))
	if result.Status != proto.TaskStatusDone {
		t.Fatalf("result = %+v", result)
	}
	if got := logLines(t, out, 1); len(got) == 0 || got[0] != "stdout|kept" {
		t.Fatalf("local log = %q", got)
	}
}

func TestOpenStepLogRejectsABadName(t *testing.T) {
	for _, task := range []*proto.Task{
		{ProjectID: "..", RunID: "r", StepName: "s"},
		{ProjectID: "p", RunID: "a/b", StepName: "s"},
		{ProjectID: "p", RunID: "r"},
	} {
		if _, err := agent.OpenStepLog(t.TempDir(), task); err == nil {
			t.Errorf("a log was opened for %+v", task)
		}
	}
}
