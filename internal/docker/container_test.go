package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"
)

// waitClient answers one ContainerWait after the other: with an error, or with exit
// code 3 for nil.
type waitClient struct {
	API
	answers []error
}

func (c *waitClient) ContainerWait(context.Context, string, dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	result, errs := make(chan container.WaitResponse, 1), make(chan error, 1)
	if err := c.answers[0]; err != nil {
		errs <- err
	} else {
		result <- container.WaitResponse{StatusCode: 3}
	}
	c.answers = c.answers[1:]
	return dockerclient.ContainerWaitResult{Result: result, Error: errs}
}

func TestWaitExit(t *testing.T) {
	defer func(d time.Duration) { askAgainEvery = d }(askAgainEvery)
	askAgainEvery = time.Millisecond
	lost, gone := errors.New("connection reset"), fmt.Errorf("no such container: %w", cerrdefs.ErrNotFound)

	exit, err := WaitExit(t.Context(), &waitClient{answers: []error{lost, lost, nil}}, "c")
	if err != nil || exit.StatusCode != 3 {
		t.Fatalf("after a lost connection = %+v, %v", exit, err)
	}
	if _, err := WaitExit(t.Context(), &waitClient{answers: []error{lost, gone}}, "c"); !cerrdefs.IsNotFound(err) {
		t.Fatalf("a container that is gone = %v", err)
	}
	askAgainEvery = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := WaitExit(ctx, &waitClient{answers: []error{lost}}, "c"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the end of ctx = %v", err)
	}
}

// An answer that is cut off is no answer; that something is not there is one.
func TestAskUntilTheDaemonAnswers(t *testing.T) {
	defer func(d time.Duration) { askAgainEvery = d }(askAgainEvery)
	askAgainEvery = time.Millisecond
	asked := 0
	if err := Ask(t.Context(), "c", func() error {
		if asked++; asked < 3 {
			return io.ErrUnexpectedEOF
		}
		return nil
	}); err != nil || asked != 3 {
		t.Fatalf("Ask = %v after %d", err, asked)
	}
	gone := fmt.Errorf("no such file: %w", cerrdefs.ErrNotFound)
	if err := Ask(t.Context(), "c", func() error { return gone }); !errors.Is(err, gone) {
		t.Fatalf("Ask = %v", err)
	}
}
