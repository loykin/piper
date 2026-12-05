package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/pipeline/worker/agent"
)

func TestTaskFilePreservesContract(t *testing.T) {
	scheduledAt := time.Date(2026, 4, 27, 12, 0, 0, 0, time.UTC)
	step := pipeline.Step{
		Name:   "train",
		Run:    pipeline.Run{Command: []string{"echo", "train"}},
		Params: map[string]any{"lr": "0.1"},
	}
	stepJSON, err := json.Marshal(step)
	if err != nil {
		t.Fatal(err)
	}
	original := &proto.Task{
		ID:        "run-1:train",
		RunID:     "run-1",
		StepName:  "train",
		Step:      stepJSON,
		Pipeline:  []byte(`{"metadata":{"name":"pipe"}}`),
		OutputDir: "/out",
		// The snapshot key rides in the task file, never in the step YAML.
		SourceSnapshot: "snapshots/snap-1/",
		Attempt:        2,
		Vars:           proto.BuiltinVars{ScheduledAt: &scheduledAt},
		RunParams:      map[string]any{"lr": "0.2"},
		Env:            []string{"PIPER_GIT_TOKEN=tok", "PIPER_GIT_USER=user"},
	}
	path := filepath.Join(t.TempDir(), "task.json")
	if err := agent.WriteTaskFile(path, original); err != nil {
		t.Fatal(err)
	}

	task, err := agent.DecodeTaskFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(task, original) {
		t.Fatalf("task contract not preserved: %#v", task)
	}
}

func TestDecodeTaskFileRejectsInvalidInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.DecodeTaskFile(path); err == nil {
		t.Fatal("expected an invalid task file to fail")
	}
}
