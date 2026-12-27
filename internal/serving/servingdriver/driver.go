// Package servingdriver defines what a host runtime (docker, a process) adds to a
// service: how its hostserver engine starts one. Its life is hostserver.Runtime's.
package servingdriver

import (
	"context"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/manifest"
)

// ContainerModelDir is the stable in-container location of a resolved model
// artifact for Docker serving runtimes.
const ContainerModelDir = "/piper/model"

// Driver starts services on the Piper host. The local serving driver wraps the
// one the composition root picks.
type Driver interface {
	// ValidateSpec rejects a service driver block this backend cannot run:
	// placement.runtime must be empty or name the backend's runtime, plus
	// what the backend needs from its own block (docker: an image).
	ValidateSpec(manifest.DriverSpec) error
	// ModelDir is the path the service reads its model folder at, given the
	// folder on the host: docker serves the read-only mount at
	// ContainerModelDir, a process the host folder itself.
	ModelDir(hostDir string) string
	// Run is hostserver.Launch.Run of the service.
	Run(ctx context.Context, s hostserver.Server, req RunRequest, onExit func(hostserver.Exit)) error
}

// RunRequest is what one service runs.
type RunRequest struct {
	Driver   manifest.DriverSpec
	Command  []string
	Env      map[string]string
	ModelDir string // on the host, see Driver.ModelDir; "" when there is no model
}
