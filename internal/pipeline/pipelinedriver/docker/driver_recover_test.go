package dockerdriver

import (
	"context"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	"github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/proto"
)

// recoverListDockerClient returns a fixed set of containers from
// ContainerList, standing in for a Docker daemon that survived a worker
// restart with piper-managed containers still present.
type recoverListDockerClient struct {
	dockerclient.APIClient
	items []container.Summary
}

func (c *recoverListDockerClient) ContainerList(_ context.Context, _ dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{Items: c.items}, nil
}

// TestDockerDriverRecoverReattachesRunningContainer freezes the driver contract's
// "recovery after restart" behavior for docker: a fresh Driver instance
// re-attaches to a still-running container discovered via its piper.*
// labels, matching the k8s equivalent
// (TestDriverRecoverScansAllowedNamespaceAndMetadata).
func TestDockerDriverRecoverReattachesRunningContainer(t *testing.T) {
	labels := map[string]string{
		labelManaged:    "true",
		labelPipeline:   "true",
		labelRuntimeID:  "worker-1",
		labelRuntimeKey: "worker-1-run-1-train-a1",
		labelTaskID:     "run-1:train",
		labelRunID:      "run-1",
		labelStepName:   "train",
		labelAttempt:    "1",
	}
	cli := &recoverListDockerClient{items: []container.Summary{
		{ID: "container-recovered", Labels: labels, State: container.StateRunning},
	}}
	d := NewWithClient(Config{RuntimeID: "worker-1"}, cli)

	handles, err := d.Recover(context.Background())
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if len(handles) != 1 {
		t.Fatalf("handles = %d, want 1", len(handles))
	}
	got := handles[0]
	if got.RuntimeKey != labels[labelRuntimeKey] || got.TaskID != labels[labelTaskID] ||
		got.RunID != labels[labelRunID] || got.StepName != labels[labelStepName] ||
		got.Attempt != 1 {
		t.Fatalf("recovered handle = %#v", got)
	}
	d.mu.Lock()
	containerID, tracked := d.active[got.RuntimeKey]
	d.mu.Unlock()
	if !tracked || containerID != "container-recovered" {
		t.Fatalf("active[%q] = %q, tracked=%v, want container-recovered tracked", got.RuntimeKey, containerID, tracked)
	}
}

// A running container keeps the deadline it was started with. One that ended
// while the server was down has none, so its own result counts.
func TestDockerDriverRecoverKeepsDeadlineOfRunningContainer(t *testing.T) {
	created := &captureDockerClient{}
	deadline := time.Now().Add(time.Minute)
	if _, err := NewWithClient(Config{RuntimeID: "worker-1"}, created).Start(context.Background(), &proto.Task{
		ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 1, Deadline: &deadline,
	}, pipelinedriver.ExecSpec{RuntimeKey: "key", Image: "python:3.11", InputDir: "/in", OutputDir: "/out"}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []container.ContainerState{container.StateRunning, container.StateExited} {
		cli := &recoverListDockerClient{items: []container.Summary{
			{ID: "container-recovered", Labels: created.create.Config.Labels, State: state},
		}}
		handles, err := NewWithClient(Config{RuntimeID: "worker-1"}, cli).Recover(context.Background())
		if err != nil || len(handles) != 1 {
			t.Fatalf("Recover = %+v, %v", handles, err)
		}
		got := handles[0].Deadline
		if state == container.StateExited && got != nil {
			t.Errorf("%s: deadline = %v, want none", state, got)
		}
		if state == container.StateRunning && (got == nil || !got.Equal(deadline)) {
			t.Errorf("%s: deadline = %v, want %v", state, got, deadline)
		}
	}
}
