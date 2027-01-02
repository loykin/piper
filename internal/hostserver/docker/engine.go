// Package docker is the hostserver.Engine that runs servers in containers.
package docker

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/workloadlog"
)

// The labels of a container: what it is, and its hostserver.Server.
const (
	labelManaged    = "piper.managed"
	labelKind       = "piper.host-server"
	labelProject    = "piper.project-id"
	labelName       = "piper.name"
	labelDeployment = "piper.deployment"
	labelPort       = "piper.port"
	labelReadyPath  = "piper.ready-path"
)

// Engine runs the servers of one kind. The daemon alone knows what runs: a
// container is found by its name, and by its labels after a restart.
type Engine struct {
	client dockerinfra.API
	kind   string
}

var _ hostserver.Engine = (*Engine)(nil)

// New returns the engine of the servers named kind, which tells them from the other
// containers Piper has on the daemon.
func New(client dockerinfra.API, kind string) *Engine {
	return &Engine{client: client, kind: kind}
}

func (e *Engine) containerName(id string) string { return "piper-" + e.kind + "-" + id }

// Run pulls the image if it is missing and starts the container options describe.
// The engine sets its name and labels. What is left of a former one goes first.
func (e *Engine) Run(ctx context.Context, s hostserver.Server, options dockerclient.ContainerCreateOptions, onExit func(hostserver.Exit)) error {
	options.Name = e.containerName(s.ID())
	options.Config.Labels = map[string]string{
		labelManaged: "true", labelKind: e.kind,
		labelProject: s.ProjectID, labelName: s.Name, labelDeployment: s.Deployment, labelPort: strconv.Itoa(s.Port), labelReadyPath: s.ReadyPath,
	}
	if err := dockerinfra.RemoveContainer(ctx, e.client, options.Name); err != nil {
		return fmt.Errorf("remove the former container: %w", err)
	}
	if err := dockerinfra.EnsureImage(ctx, e.client, options.Config.Image); err != nil {
		return err
	}
	// Past the pull a stop takes the container down instead of interrupting.
	ctx = context.WithoutCancel(ctx)
	created, err := e.client.ContainerCreate(ctx, options)
	if err != nil {
		return fmt.Errorf("create container: %w", err)
	}
	if _, err := e.client.ContainerStart(ctx, created.ID, dockerclient.ContainerStartOptions{}); err != nil {
		// It can run all the same, when only the answer was lost.
		_ = dockerinfra.Ask(ctx, created.ID, func() error { return dockerinfra.RemoveContainer(ctx, e.client, created.ID) })
		return fmt.Errorf("start container: %w", err)
	}
	slog.Info("host server container started", "container", options.Name, "container_id", created.ID, "endpoint", s.Endpoint())
	e.watch(created.ID, onExit)
	return nil
}

// watch removes the container when it exits, and says so. It goes by the id: by
// then the name may be that of the next start.
func (e *Engine) watch(id string, onExit func(hostserver.Exit)) {
	ctx := context.Background()
	go func() {
		result, err := dockerinfra.WaitExit(ctx, e.client, id)
		exit := hostserver.Exit{Failed: err != nil || result.StatusCode != 0}
		if exit.Failed { // the log goes with the container
			exit.LastLine = dockerinfra.LastLine(ctx, e.client, id)
		}
		if err := dockerinfra.RemoveContainer(ctx, e.client, id); err != nil {
			slog.Warn("host server: cannot remove its container", "container_id", id, "err", err)
		}
		onExit(exit)
	}()
}

// Stop implements hostserver.Engine.
func (e *Engine) Stop(ctx context.Context, projectID, name string) error {
	return dockerinfra.StopContainer(ctx, e.client, e.containerName(hostserver.ID(projectID, name)), 10*time.Second)
}

// Logs implements hostserver.Engine.
func (e *Engine) Logs(ctx context.Context, projectID, name, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	return dockerinfra.ReadLogs(ctx, e.client, e.containerName(hostserver.ID(projectID, name)), cursor, follow, emit)
}

// RemoveLog implements hostserver.Engine: the log is gone with the container.
func (e *Engine) RemoveLog(string, string) error { return nil }

// Recover implements hostserver.Engine.
func (e *Engine) Recover(ctx context.Context, found func(hostserver.Server) func(hostserver.Exit), ended func(hostserver.Server, hostserver.Exit)) error {
	list, err := e.client.ContainerList(ctx, dockerclient.ContainerListOptions{
		All: true, Filters: dockerclient.Filters{}.Add("label", labelKind+"="+e.kind),
	})
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for _, item := range list.Items {
		port, _ := strconv.Atoi(item.Labels[labelPort])
		s := hostserver.Server{
			ProjectID: item.Labels[labelProject], Name: item.Labels[labelName], Deployment: item.Labels[labelDeployment],
			Port: port, ReadyPath: item.Labels[labelReadyPath],
		}
		if item.State == container.StateRunning || item.State == container.StateRestarting {
			e.watch(item.ID, found(s))
			continue
		}
		exit := hostserver.Exit{Failed: true}
		if result, err := e.client.ContainerInspect(ctx, item.ID, dockerclient.ContainerInspectOptions{}); err == nil && result.Container.State != nil {
			exit.Failed = result.Container.State.ExitCode != 0
		}
		if err := dockerinfra.RemoveContainer(ctx, e.client, item.ID); err != nil {
			slog.Warn("host server: cannot remove its container", "container_id", item.ID, "err", err)
		}
		ended(s, exit)
	}
	return nil
}
