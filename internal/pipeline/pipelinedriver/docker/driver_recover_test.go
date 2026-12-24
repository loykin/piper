package dockerdriver

import (
	"context"
	"errors"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	"github.com/loykin/piper/internal/proto"
)

// inspectDockerClient is a daemon with the given containers, by name. Any
// other call than inspect panics: Recover touches nothing else.
type inspectDockerClient struct {
	dockerclient.APIClient
	containers map[string]container.InspectResponse
	err        error
}

func (c *inspectDockerClient) ContainerInspect(_ context.Context, name string, _ dockerclient.ContainerInspectOptions) (dockerclient.ContainerInspectResult, error) {
	if c.err != nil {
		return dockerclient.ContainerInspectResult{}, c.err
	}
	found, ok := c.containers[name]
	if !ok {
		return dockerclient.ContainerInspectResult{}, cerrdefs.ErrNotFound
	}
	return dockerclient.ContainerInspectResult{Container: found}, nil
}

// Only the asked step's container is taken over, never that of another run,
// which may belong to another server on the same daemon. A running one keeps
// the step's deadline; one that ended meanwhile has none, so its own result
// counts.
func TestDockerDriverRecoverTakesOnlyTheStepsContainer(t *testing.T) {
	d := NewWithClient(Config{RuntimeID: "worker-1"}, &inspectDockerClient{containers: map[string]container.InspectResponse{
		"running":      {ID: "container-1", State: &container.State{Running: true}},
		"ended":        {ID: "container-2", State: &container.State{}},
		"other-server": {ID: "container-3", State: &container.State{Running: true}},
	}})
	deadline := time.Now().Add(time.Minute)
	task := &proto.Task{ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 1, Deadline: &deadline}
	for key, want := range map[string]*time.Time{"running": &deadline, "ended": nil} {
		handle, err := d.Recover(context.Background(), task, key)
		if err != nil || handle.RuntimeKey != key || handle.TaskID != task.ID || handle.Deadline != want {
			t.Fatalf("Recover(%s) = %+v, %v", key, handle, err)
		}
	}
	if len(d.active) != 2 || d.active["running"] != "container-1" || d.active["ended"] != "container-2" {
		t.Fatalf("active = %v", d.active)
	}
}

// A daemon that does not answer says nothing about the container; the gone
// container is covered by the driver contract.
func TestDockerDriverRecoverReportsThatItCouldNotLook(t *testing.T) {
	d := NewWithClient(Config{}, &inspectDockerClient{err: errors.New("daemon unreachable")})
	if handle, err := d.Recover(context.Background(), &proto.Task{}, "key"); err == nil {
		t.Fatalf("Recover = %+v, want the daemon's error", handle)
	}
}
