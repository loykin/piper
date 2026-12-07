package dockerdriver

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	dockerclient "github.com/moby/moby/client"

	"github.com/loykin/piper/internal/pipeline"
	pipelinedriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/proto"
)

func TestDockerRuntimeE2E_CommandCompletes(t *testing.T) {
	image := os.Getenv("PIPER_PIPELINE_DOCKER_E2E_IMAGE")
	if image == "" {
		t.Skip("set PIPER_PIPELINE_DOCKER_E2E_IMAGE to run Docker pipeline e2e")
	}

	d, err := New(Config{RuntimeID: "docker-e2e"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	step := pipeline.Step{Name: "proof", Run: pipeline.Run{Command: []string{"sh", "-c", "echo docker-e2e > $PIPER_OUTPUT_DIR/proof.txt"}}}
	stepJSON, err := json.Marshal(step)
	if err != nil {
		t.Fatal(err)
	}
	task := &proto.Task{
		ProjectID: "default",
		ID:        "docker-e2e-run:proof",
		RunID:     "docker-e2e-run",
		StepName:  "proof",
		Step:      stepJSON,
		Attempt:   1,
		CreatedAt: time.Now().UTC(),
		// The agent requires a store; a file store inside the container is
		// enough for a step with no outputs.
		// The token is never checked by a file store; it is here so the
		// inspect below can prove it is not on argv or in env.
		Access: proto.Access{StorageURL: "file:///tmp/piper-e2e-store", Token: "ppt1.default.e2e-token-sentinel"},
	}
	handle, err := d.Start(context.Background(), task, pipelinedriver.ExecSpec{
		RuntimeKey: "docker-e2e-run-proof-a1",
		Image:      image,
		InputDir:   "/piper-inputs",
		OutputDir:  "/piper-outputs",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Store access travels only in the copied-in task file: neither the
	// storage URL nor the token is in the container's argv or env.
	d.mu.Lock()
	containerID := d.active[handle.RuntimeKey]
	d.mu.Unlock()
	inspect, err := d.client.ContainerInspect(context.Background(), containerID, dockerclient.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := inspect.Container.Config
	exposed := append(append(append([]string{}, cfg.Entrypoint...), cfg.Cmd...), cfg.Env...)
	exposed = append(exposed, inspect.Container.Args...)
	for _, v := range exposed {
		if strings.Contains(v, task.Access.Token) || strings.Contains(v, task.Access.StorageURL) || strings.Contains(v, "--storage") {
			t.Fatalf("container argv/env exposes store access: %q in %v", v, exposed)
		}
	}
	exit, err := d.Wait(context.Background(), handle)
	if err != nil {
		t.Fatal(err)
	}
	if exit.InfraFailure != nil {
		t.Fatalf("container infrastructure failure: %v", exit.InfraFailure)
	}
	// The result is copied out of the container; no host directory is mounted,
	// so the step's write to $PIPER_OUTPUT_DIR proves the copied-in root works.
	if exit.Result == nil {
		t.Fatal("Wait returned no result")
	}
	if exit.Result.Status != "done" {
		t.Fatalf("task status = %q, error = %q", exit.Result.Status, exit.Result.Error)
	}
}
