// Package servingdriver defines the runtime-driver contract for services.
package servingdriver

import (
	"context"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/workloadlog"
)

// ContainerModelDir is the stable in-container location of a resolved model
// artifact for Docker serving runtimes.
const ContainerModelDir = "/piper/model"

// Driver runs services on the Piper host (docker or a process). The local
// serving driver wraps the one the composition root picks.
type Driver interface {
	// ValidateSpec rejects a service driver block this backend cannot run:
	// placement.runtime must be empty or name the backend's runtime, plus
	// what the backend needs from its own block (docker: an image).
	ValidateSpec(manifest.DriverSpec) error
	// ModelDir is the path the service reads its model folder at, given the
	// folder on the host: docker serves the read-only mount at
	// ContainerModelDir, a process the host folder itself.
	ModelDir(hostDir string) string
	Deploy(context.Context, DeployRequest) (string, error)
	Stop(context.Context, string) error
	// Logs reads the log of the service with this runtime name as
	// workloadlog.Read does, unmasked.
	Logs(ctx context.Context, runtimeName, cursor string, follow bool, emit func(workloadlog.Line) error) error
	// RemoveLog deletes what is kept of the log of a stopped service.
	RemoveLog(runtimeName string) error
}

type Recoverable interface {
	Recover(
		context.Context,
		func(RecoveredHandle) func(status string),
		func(RecoveredHandle, string),
	) error
}

type RecoveredHandle struct {
	ProjectID   string
	Name        string
	RuntimeName string
	Port        int
}

type DeployRequest struct {
	ProjectID   string
	Name        string
	RuntimeName string
	Image       string
	Docker      *manifest.DriverDockerSpec
	Command     []string
	Env         map[string]string
	// ModelDir is the artifact directory on the Piper host. Docker runtimes
	// bind-mount it read-only at ContainerModelDir; process runtimes already
	// access the host path directly through Env.
	ModelDir   string
	Port       int
	HealthPath string
	GPUs       string
	// OnExit gets the last line the service printed when it failed, unmasked.
	OnExit func(status, lastLine string)
}
