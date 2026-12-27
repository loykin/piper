// Package notebookdriver defines what a host runtime (docker, a process) adds to a
// notebook: how its hostserver engine starts one. Its life is hostserver.Runtime's.
package notebookdriver

import (
	"context"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/notebook"
)

// Driver starts notebook servers on the Piper host. The local notebook driver wraps
// the one the composition root picks.
type Driver interface {
	// ValidateSpec rejects a spec this backend cannot run: placement.runtime
	// must be empty or name the backend's runtime, plus what the backend
	// needs from its driver block. It is notebook.Driver.ValidateSpec of the
	// local driver that wraps the backend.
	ValidateSpec(notebook.Notebook) error
	// Env is the Python environment the server uses on the host
	// (notebook.NotebookServer.Env), "" when it is in the image.
	Env(spec notebook.Notebook, workDir string) string
	// Run is hostserver.Launch.Run of the notebook server.
	Run(ctx context.Context, s hostserver.Server, req RunRequest, onExit func(hostserver.Exit)) error
}

// RunRequest is what one notebook server runs.
type RunRequest struct {
	Spec     notebook.Notebook
	WorkDir  string
	Token    string
	BaseURL  string
	ExtraEnv []string // merged plain + resolved secret env vars ("KEY=value")
}
