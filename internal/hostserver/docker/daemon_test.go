package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/docker/dockertest"
)

// daemon answers as the Docker daemon does, and runs the command of a container as a
// process of this host.
type daemon struct {
	dockertest.Images
	mu         sync.Mutex
	containers []*fakeContainer
	created    int
	removeErr  error
}

type fakeContainer struct {
	id, name string
	options  dockerclient.ContainerCreateOptions
	cmd      *exec.Cmd
	output   lockedBuffer // as ContainerLogs sends it
	code     int
	exited   chan struct{}
	removing bool
	removed  chan struct{}
}

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func newDaemon(t *testing.T) *daemon {
	d := &daemon{}
	t.Cleanup(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, c := range d.containers {
			c.signal(syscall.SIGKILL)
		}
	})
	return d
}

func (d *daemon) find(ref string) (*fakeContainer, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.containers {
		if c.id == ref || c.name == ref {
			return c, nil
		}
	}
	return nil, fmt.Errorf("no such container: %s: %w", ref, cerrdefs.ErrNotFound)
}

func (c *fakeContainer) over() bool {
	select {
	case <-c.exited:
		return true
	default:
		return false
	}
}

func (c *fakeContainer) signal(sig syscall.Signal) {
	if c.cmd != nil && !c.over() {
		_ = syscall.Kill(-c.cmd.Process.Pid, sig)
	}
}

func (d *daemon) ContainerCreate(_ context.Context, options dockerclient.ContainerCreateOptions) (dockerclient.ContainerCreateResult, error) {
	var none dockerclient.ContainerCreateResult
	if err := d.CheckCreate(options.Config.Image); err != nil {
		return none, err
	}
	if _, err := d.find(options.Name); err == nil {
		return none, fmt.Errorf("the container name %q is already in use: %w", options.Name, cerrdefs.ErrConflict)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.created++
	c := &fakeContainer{id: fmt.Sprint("id-", d.created), name: options.Name, options: options, exited: make(chan struct{}), removed: make(chan struct{})}
	d.containers = append(d.containers, c)
	return dockerclient.ContainerCreateResult{ID: c.id}, nil
}

func (d *daemon) ContainerStart(_ context.Context, ref string, _ dockerclient.ContainerStartOptions) (dockerclient.ContainerStartResult, error) {
	var none dockerclient.ContainerStartResult
	c, err := d.find(ref)
	if err != nil {
		return none, err
	}
	args := slices.Concat(c.options.Config.Entrypoint, c.options.Config.Cmd)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(cmd.Environ(), c.options.Config.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return none, err
	}
	c.cmd = cmd
	go func() {
		var read sync.WaitGroup
		read.Go(func() { c.keep(stdcopy.Stdout, stdout) })
		read.Go(func() { c.keep(stdcopy.Stderr, stderr) })
		read.Wait()
		_ = cmd.Wait()
		c.code = cmd.ProcessState.ExitCode()
		close(c.exited)
	}()
	return none, nil
}

func (c *fakeContainer) keep(stream stdcopy.StdType, r io.Reader) {
	for lines := bufio.NewScanner(r); lines.Scan(); {
		text := time.Now().Format(time.RFC3339Nano) + " " + lines.Text() + "\n"
		header := [8]byte{byte(stream)}
		binary.BigEndian.PutUint32(header[4:], uint32(len(text)))
		c.output.mu.Lock()
		c.output.Write(append(header[:], text...))
		c.output.mu.Unlock()
	}
}

func (d *daemon) ContainerStop(_ context.Context, ref string, _ dockerclient.ContainerStopOptions) (dockerclient.ContainerStopResult, error) {
	c, err := d.find(ref)
	if err == nil && c.cmd != nil {
		c.signal(syscall.SIGTERM)
		<-c.exited
	}
	return dockerclient.ContainerStopResult{}, err
}

func (d *daemon) ContainerRemove(_ context.Context, ref string, _ dockerclient.ContainerRemoveOptions) (dockerclient.ContainerRemoveResult, error) {
	var none dockerclient.ContainerRemoveResult
	c, err := d.find(ref)
	if err != nil {
		return none, err
	}
	d.mu.Lock()
	err = d.removeErr
	if err == nil && c.removing {
		err = fmt.Errorf("removal of container %s is already in progress: %w", ref, cerrdefs.ErrConflict)
	}
	c.removing = c.removing || err == nil
	d.mu.Unlock()
	if err != nil {
		return none, err
	}
	c.signal(syscall.SIGKILL)
	if c.cmd != nil {
		<-c.exited
	}
	time.Sleep(20 * time.Millisecond) // it unmounts the file system
	d.mu.Lock()
	defer d.mu.Unlock()
	d.containers = slices.DeleteFunc(d.containers, func(other *fakeContainer) bool { return other == c })
	close(c.removed)
	return none, nil
}

func (d *daemon) ContainerWait(_ context.Context, ref string, options dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	result, errs := make(chan container.WaitResponse, 1), make(chan error, 1)
	c, err := d.find(ref)
	if err != nil {
		errs <- err
		return dockerclient.ContainerWaitResult{Result: result, Error: errs}
	}
	until := c.exited
	if options.Condition == container.WaitConditionRemoved {
		until = c.removed
	}
	go func() {
		<-until
		result <- container.WaitResponse{StatusCode: int64(c.code)}
	}()
	return dockerclient.ContainerWaitResult{Result: result, Error: errs}
}

func (d *daemon) ContainerList(_ context.Context, options dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var list dockerclient.ContainerListResult
	for _, c := range d.containers {
		matches := true
		for want := range options.Filters["label"] {
			key, value, _ := strings.Cut(want, "=")
			matches = matches && c.options.Config.Labels[key] == value
		}
		if !matches {
			continue
		}
		state := container.StateRunning
		if c.over() {
			state = container.StateExited
		}
		list.Items = append(list.Items, container.Summary{ID: c.id, State: state, Labels: c.options.Config.Labels})
	}
	return list, nil
}

func (d *daemon) ContainerInspect(_ context.Context, ref string, _ dockerclient.ContainerInspectOptions) (dockerclient.ContainerInspectResult, error) {
	c, err := d.find(ref)
	if err != nil {
		return dockerclient.ContainerInspectResult{}, err
	}
	return dockerclient.ContainerInspectResult{Container: container.InspectResponse{State: &container.State{ExitCode: c.code}}}, nil
}

func (d *daemon) ContainerLogs(_ context.Context, ref string, _ dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	c, err := d.find(ref)
	if err != nil {
		return nil, err
	}
	c.output.mu.Lock()
	defer c.output.mu.Unlock()
	return io.NopCloser(bytes.NewReader(bytes.Clone(c.output.Bytes()))), nil
}

var _ dockerinfra.API = (*daemon)(nil)

var errBusy = errors.New("device or resource busy")
