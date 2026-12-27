//go:build !windows

package execplane

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	agentpkg "github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
)

// A stop signals the agent's process group. The agent outlives its command,
// stores the log and then delivers the result.
func TestAgentExecStoresTheLogOfAStoppedStep(t *testing.T) {
	step, err := json.Marshal(pipeline.Step{Name: "train", Run: pipeline.Run{Command: []string{"sh", "-c", "echo started; sleep 60"}}})
	if err != nil {
		t.Fatal(err)
	}
	dir, store := t.TempDir(), t.TempDir()
	taskFile, resultFile := filepath.Join(dir, "task.json"), filepath.Join(dir, "result.json")
	if err := agentpkg.WriteTaskFile(taskFile, &proto.Task{
		ProjectID: "p", ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 1, Step: step,
		Access: proto.Access{StorageURL: "file://" + store},
	}); err != nil {
		t.Fatal(err)
	}
	// This package's init runs the agent for these arguments, as in the piper binary.
	cmd := exec.Command(os.Args[0], "agent", "exec", "--task-file="+taskFile, "--output-dir="+dir, "--input-dir="+dir, "--result-file="+resultFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	key := objectkey.StepLog("p", "run-1", "train", 1)
	live := objectkey.LocalPath(dir, key)
	waitFor(t, func() bool { data, _ := os.ReadFile(live); return bytes.Contains(data, []byte(" stdout started\n")) })

	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := agentpkg.ReadAgentResult(data); err != nil || result.Status != proto.TaskStatusFailed {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if data, err := os.ReadFile(objectkey.LocalPath(store, key)); err != nil || !bytes.Contains(data, []byte(" stdout started\n")) {
		t.Fatalf("stored log = %q, %v", data, err)
	}
	if _, err := os.Stat(live); !os.IsNotExist(err) {
		t.Fatalf("the local file stays: %v", err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met")
		}
	}
}
