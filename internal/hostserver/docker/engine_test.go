package docker

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
)

const image = "server:test"

// shell is a container that runs script, with an init that passes signals on.
func shell(image, script, listenHost string, port int) dockerclient.ContainerCreateOptions {
	private, init := network.MustParsePort(strconv.Itoa(port)+"/tcp"), true
	return dockerclient.ContainerCreateOptions{
		Config: &container.Config{
			Image: image, Entrypoint: []string{"sh", "-c"}, Cmd: []string{script}, Env: []string{"LISTEN_HOST=" + listenHost},
			ExposedPorts: network.PortSet{private: struct{}{}},
		},
		HostConfig: &container.HostConfig{Init: &init, PortBindings: network.PortMap{
			private: {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: strconv.Itoa(port)}},
		}},
	}
}

func TestContract(t *testing.T) {
	daemons := map[*testing.T]*daemon{}
	enginetest.RunContract(t, func(t *testing.T, kind string) enginetest.Opened {
		if daemons[t] == nil {
			daemons[t] = newDaemon(t)
		}
		e := New(daemons[t], kind)
		return enginetest.Opened{Engine: e, Run: func(ctx context.Context, s hostserver.Server, script string, onExit func(hostserver.Exit)) error {
			return e.Run(ctx, s, shell(image, script, "127.0.0.1", s.Port), onExit)
		}}
	})
}

// The same with the daemon of this host and an image it has, which needs perl.
func TestDockerEngineE2E_Contract(t *testing.T) {
	image := os.Getenv("PIPER_HOSTSERVER_DOCKER_E2E_IMAGE")
	if image == "" {
		t.Skip("set PIPER_HOSTSERVER_DOCKER_E2E_IMAGE to a Debian image to run the engine contract on the Docker daemon")
	}
	client, err := dockerinfra.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ImageInspect(t.Context(), image); err != nil {
		t.Skipf("Docker or its image %q is not available: %v", image, err)
	}
	enginetest.RunContract(t, func(_ *testing.T, kind string) enginetest.Opened {
		e := New(client, "e2e-"+kind)
		return enginetest.Opened{Engine: e, Run: func(ctx context.Context, s hostserver.Server, script string, onExit func(hostserver.Exit)) error {
			return e.Run(ctx, s, shell(image, script, "0.0.0.0", s.Port), onExit)
		}}
	})
}

var demo = hostserver.Server{ProjectID: "p", Name: "s", Port: 18080, ReadyPath: "/"}

func runDemo(t *testing.T, e *Engine, script string) error {
	t.Helper()
	return e.Run(t.Context(), demo, shell(image, script, "127.0.0.1", demo.Port), func(hostserver.Exit) {})
}

// A fresh Docker installation has none of the images a manifest names; a missing one
// is pulled, as kubelet does for the k8s runtime.
func TestRunPullsAMissingImage(t *testing.T) {
	d := newDaemon(t)
	d.Missing = map[string]bool{image: true}
	if err := runDemo(t, New(d, "kind"), "sleep 600"); err != nil {
		t.Fatal(err)
	}
	if got := d.PulledImages(); !slices.Equal(got, []string{image}) {
		t.Fatalf("pulled = %q", got)
	}
}

// The name is what stands in the way of a second start, so it must tell every
// server from the others.
func TestContainerIsNamedAfterTheServer(t *testing.T) {
	d := newDaemon(t)
	if err := runDemo(t, New(d, "kind"), "sleep 600"); err != nil {
		t.Fatal(err)
	}
	if c, err := d.find("piper-kind-p__s"); err != nil || c.options.Config.Labels[labelManaged] != "true" {
		t.Fatalf("container = %+v, %v", c, err)
	}
}

// A container that died while Piper was down and cannot be removed does not keep
// Piper from starting: its end is reported, and the next start of the name removes
// it or says why it cannot.
func TestRecoverOfADeadContainerThatStays(t *testing.T) {
	d := newDaemon(t)
	d.removeErr = errBusy
	for name, code := range map[string]int{"failed": 3, "done": 0} {
		options := shell(image, "", "", 18080)
		options.Name = "piper-kind-p__" + name
		options.Config.Labels = map[string]string{labelKind: "kind", labelProject: "p", labelName: name, labelPort: "18080", labelReadyPath: "/"}
		if _, err := d.ContainerCreate(t.Context(), options); err != nil {
			t.Fatal(err)
		}
		c, _ := d.find(options.Name)
		c.code = code
		close(c.exited)
	}
	e, over := New(d, "kind"), map[string]bool{}
	if err := e.Recover(t.Context(), func(s hostserver.Server) func(hostserver.Exit) {
		t.Fatalf("found %+v", s)
		return nil
	}, func(s hostserver.Server, exit hostserver.Exit) { over[s.Name] = exit.Failed }); err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"failed": true, "done": false}; !maps.Equal(over, want) {
		t.Fatalf("over = %v, want %v", over, want)
	}

	next := hostserver.Server{ProjectID: "p", Name: "failed", Port: 18080, ReadyPath: "/"}
	start := func() error {
		return e.Run(t.Context(), next, shell(image, "sleep 600", "127.0.0.1", 18080), func(hostserver.Exit) {})
	}
	if err := start(); !errors.Is(err, errBusy) {
		t.Fatalf("start = %v, want %v", err, errBusy)
	}
	d.mu.Lock()
	d.removeErr = nil
	d.mu.Unlock()
	if err := start(); err != nil {
		t.Fatal(err)
	}
}

// Stop and the watcher of the exit remove the container at the same time. Stop is
// a success, and returns when the container is gone, whichever of them was first.
func TestStopWaitsForARemovalUnderWay(t *testing.T) {
	d := newDaemon(t)
	e := New(d, "kind")
	for range 20 {
		if err := runDemo(t, e, "exec sleep 600"); err != nil {
			t.Fatal(err)
		}
		if err := e.Stop(t.Context(), demo.ProjectID, demo.Name); err != nil {
			t.Fatal(err)
		}
		if _, err := d.find("piper-kind-p__s"); err == nil {
			t.Fatal("the container is there after Stop")
		}
	}
}

// lossy is a daemon whose connection is lost while a container is waited for.
type lossy struct {
	*daemon
	waits chan struct{}
}

func (d lossy) ContainerWait(context.Context, string, dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	errs := make(chan error, 1)
	errs <- errors.New("connection reset")
	d.waits <- struct{}{}
	return dockerclient.ContainerWaitResult{Error: errs}
}

func TestLostConnectionIsNotAnExit(t *testing.T) {
	d := lossy{newDaemon(t), make(chan struct{}, 1)}
	exited := make(chan struct{})
	e := New(d, "kind")
	if err := e.Run(t.Context(), demo, shell(image, "sleep 600", "127.0.0.1", demo.Port), func(hostserver.Exit) { close(exited) }); err != nil {
		t.Fatal(err)
	}
	<-d.waits
	select {
	case <-exited:
		t.Fatal("reported as an exit")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := d.find("piper-kind-p__s"); err != nil {
		t.Fatalf("the container that runs was removed: %v", err)
	}
}

// cutStart is a daemon whose connection is lost while a container starts.
type cutStart struct {
	*daemon
	removals atomic.Int32
}

func (d *cutStart) ContainerStart(ctx context.Context, ref string, options dockerclient.ContainerStartOptions) (dockerclient.ContainerStartResult, error) {
	if _, err := d.daemon.ContainerStart(ctx, ref, options); err != nil {
		return dockerclient.ContainerStartResult{}, err
	}
	return dockerclient.ContainerStartResult{}, errors.New("connection reset")
}

func (d *cutStart) ContainerRemove(ctx context.Context, ref string, options dockerclient.ContainerRemoveOptions) (dockerclient.ContainerRemoveResult, error) {
	if ref == "id-1" && d.removals.Add(1) == 1 {
		return dockerclient.ContainerRemoveResult{}, errors.New("connection refused")
	}
	return d.daemon.ContainerRemove(ctx, ref, options)
}

// Nobody knows of a server whose start failed, so nothing of it may run.
func TestFailedRunLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	d := &cutStart{daemon: newDaemon(t)}
	err := New(d, "kind").Run(t.Context(), demo, shell(image, "sleep 600", "127.0.0.1", demo.Port), func(hostserver.Exit) {})
	if err == nil {
		t.Fatal("Run succeeded")
	}
	if _, err := d.find("piper-kind-p__s"); err == nil {
		t.Fatal("the container runs on")
	}
}
