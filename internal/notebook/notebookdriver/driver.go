// Package notebookdriver defines the runtime-driver contract for notebooks.
package notebookdriver

import (
	"context"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/workloadlog"
)

// Driver controls a notebook execution backend.
type Driver interface {
	// ValidateSpec rejects a spec this backend cannot run: placement.runtime
	// must be empty or name the backend's runtime, plus what the backend
	// needs from its driver block. It is notebook.Driver.ValidateSpec of the
	// local driver that wraps the backend.
	ValidateSpec(notebook.Notebook) error
	Start(context.Context, StartRequest) (*StartedHandle, error)
	Stop(context.Context, string) error
	// Logs reads the log of the server with this runtime name as
	// workloadlog.Read does, unmasked.
	Logs(ctx context.Context, runtimeName, cursor string, follow bool, emit func(workloadlog.Line) error) error
	// RemoveLog deletes what is kept of the log of a stopped server.
	RemoveLog(runtimeName string) error
}

// Recoverable is implemented by drivers that can rediscover workloads after a
// server restart.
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

type StartRequest struct {
	RuntimeName string
	ProjectID   string
	Name        string
	Spec        notebook.Notebook
	WorkDir     string
	Port        int
	Token       string
	BaseURL     string
	ExtraEnv    []string // merged plain + resolved secret env vars ("KEY=value")
	OnExit      func(status, lastLine string)
}

type StartedHandle struct {
	Endpoint    string
	PID         int
	Token       string
	EnvPath     string
	ContainerID string
}
