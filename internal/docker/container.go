package docker

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"
)

// askAgainEvery is how long Ask waits after the daemon could not be asked.
var askAgainEvery = 5 * time.Second

// Ask asks the daemon about a container until it answers, and returns nil, or the
// error of a container or file that is not there. Any other error says that the
// daemon could not be asked, and nothing about the container. It ends with ctx.
func Ask(ctx context.Context, containerID string, ask func() error) error {
	for {
		err := ask()
		if err == nil || cerrdefs.IsNotFound(err) {
			return err
		}
		if ctx.Err() == nil {
			slog.Warn("docker: cannot ask about a container, trying again", "container_id", containerID, "err", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(askAgainEvery):
		}
	}
}

// WaitExit returns how a container ended, once it has, and an error for one that is
// gone and when ctx ends (Ask).
func WaitExit(ctx context.Context, cli API, containerID string) (exit container.WaitResponse, err error) {
	err = Ask(ctx, containerID, func() error {
		wait := cli.ContainerWait(ctx, containerID, dockerclient.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-wait.Error:
			return err
		case exit = <-wait.Result:
			return nil
		}
	})
	return exit, err
}

// StopContainer gives a container grace to end and removes it. It returns nil once
// the container is gone, also when it was before; after an error it may still run.
func StopContainer(ctx context.Context, cli API, ref string, grace time.Duration) error {
	timeout := int(grace.Seconds())
	if _, err := cli.ContainerStop(ctx, ref, dockerclient.ContainerStopOptions{Timeout: &timeout}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("stop container: %w", err)
	}
	if err := RemoveContainer(ctx, cli, ref); err != nil {
		return fmt.Errorf("remove container: %w", err)
	}
	return nil
}

// RemoveContainer kills a container and returns when it is gone, whoever removes it:
// a stop and the one who waits for the exit do at the same time.
func RemoveContainer(ctx context.Context, cli API, ref string) error {
	_, err := cli.ContainerRemove(ctx, ref, dockerclient.ContainerRemoveOptions{Force: true})
	if err != nil && strings.Contains(err.Error(), "already in progress") {
		wait := cli.ContainerWait(ctx, ref, dockerclient.ContainerWaitOptions{Condition: container.WaitConditionRemoved})
		select {
		case err = <-wait.Error:
		case <-wait.Result:
			err = nil
		}
	}
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}
