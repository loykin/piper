package serving

import (
	"context"
	"errors"
)

// ErrModelNotFound marks a model reference that names nothing: a run, an
// artifact with no objects, or an upload that does not exist in the
// project. The resolver (internal/artifact) returns it before anything
// touches a running version, and the handlers answer 400 with its message.
var ErrModelNotFound = errors.New("model not found")

// ModelTarget declares where a driver needs the resolved model folder.
type ModelTarget string

const (
	// ModelTargetLocal: a folder on the Piper host (docker bind mount,
	// baremetal process). ResolvedModel.LocalPath is set.
	ModelTargetLocal ModelTarget = "local"
	// ModelTargetRemote: the workload fetches the folder itself from the
	// store by ResolvedModel.Key (k8s init container).
	ModelTargetRemote ModelTarget = "remote"
)

// ResolvedModel is the model folder a driver serves at $PIPER_MODEL_DIR.
type ResolvedModel struct {
	// RunID is the run the artifact came from; empty for an upload.
	RunID string
	// Key is the storage key of the model folder.
	Key string
	// LocalPath is the folder on the Piper host; set only for
	// ModelTargetLocal drivers.
	LocalPath string
}

// Driver abstracts the installation-owned runtime that executes a service.
// Piper calls it in-process; implementations talk directly to Kubernetes,
// Docker, or the local process supervisor.
type Driver interface {
	// ModelTarget declares how this driver expects the model folder to be
	// delivered. K8s returns ModelTargetRemote because pods cannot access
	// Piper's local filesystem; Docker and baremetal return ModelTargetLocal.
	ModelTarget() ModelTarget
	Deploy(ctx context.Context, spec ModelService, model ResolvedModel, yamlStr string) (*Service, error)
	Stop(ctx context.Context, svc *Service) error
}
