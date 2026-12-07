package commands

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/loykin/piper/internal/pipeline"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
)

func TestAgentExecWritesResultForParentWorker(t *testing.T) {
	stepJSON, err := json.Marshal(pipeline.Step{Name: "agent-step", Run: pipeline.Run{Command: []string{"echo", "hello from agent"}}})
	if err != nil {
		t.Fatal(err)
	}
	task := &proto.Task{ProjectID: "project-a", ID: "run-agent:agent-step", RunID: "run-agent", StepName: "agent-step", Step: stepJSON,
		Access: proto.Access{StorageURL: "file://" + t.TempDir()}}
	dir := t.TempDir()
	taskFile := filepath.Join(dir, "task.json")
	if err := agent.WriteTaskFile(taskFile, task); err != nil {
		t.Fatal(err)
	}
	resultFile := filepath.Join(dir, "result.json")
	if err := runAgentExec(context.Background(), agentExecFlags{
		taskFile: taskFile, outputDir: dir, inputDir: dir, resultFile: resultFile,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	result, err := agent.ReadAgentResult(data)
	if err != nil {
		t.Fatal(err)
	}
	if result.TaskID != task.ID || result.Status != proto.TaskStatusDone {
		t.Fatalf("result = %+v", result)
	}
}

func TestDriverEnvValueReadsGitCredentialEnv(t *testing.T) {
	env := []string{"OTHER=value", "PIPER_GIT_USER=git-user", "PIPER_GIT_TOKEN=git-token"}
	if got := pdriver.EnvValue(env, "PIPER_GIT_USER"); got != "git-user" {
		t.Fatalf("PIPER_GIT_USER = %q", got)
	}
	if got := pdriver.EnvValue(env, "PIPER_GIT_TOKEN"); got != "git-token" {
		t.Fatalf("PIPER_GIT_TOKEN = %q", got)
	}
	if got := pdriver.EnvValue(env, "MISSING"); got != "" {
		t.Fatalf("MISSING = %q", got)
	}
}
