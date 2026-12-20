package notebook

import (
	"context"
)

// Driver abstracts notebook lifecycle from the server's perspective. The
// Manager stays backend-agnostic: it persists desired lifecycle state and
// calls this interface, while the direct-runtime driver implements process,
// Docker, or Kubernetes details for the installation's configured runtime.
type Driver interface {
	// ValidateSpec is the runtime's only gate for a notebook: it rejects a
	// spec this runtime cannot run, before Manager creates any record, so
	// the caller gets a 400 instead of a failed notebook. Every
	// implementation checks placement.runtime against its own runtime and
	// what it needs from its driver block (docker: an image; k8s: an image
	// in driver.k8s or the pod_template, a namespace in runtime.namespaces).
	ValidateSpec(spec Notebook) error

	// ValidateNewVolume rejects a spec whose new volume this runtime
	// cannot provision (k8s: volume.size is required). Manager calls it,
	// synchronously, only on the path that provisions a new volume.
	ValidateNewVolume(spec Notebook) error

	// ProvisionVolume allocates backing storage for vol.
	// Bare-metal: creates a host work directory and sets vol.WorkDir.
	// K8s: creates a PersistentVolumeClaim and reports the notebook container work dir.
	ProvisionVolume(ctx context.Context, vol *NotebookVolume, spec Notebook) error

	// Start launches a notebook server with vol mounted.
	// Process: starts JupyterLab on the Piper host.
	// Docker: starts a managed notebook container on the Piper host.
	// K8s: creates or updates StatefulSet/Service resources in the cluster.
	Start(ctx context.Context, spec Notebook, vol *NotebookVolume, yamlStr string) (*NotebookServer, error)

	// Stop terminates the server without touching storage.
	// Process/Docker: stops the runtime instance. K8s: scales the StatefulSet down.
	Stop(ctx context.Context, nb *NotebookServer) error

	// Remove deletes every runtime object the notebook server owns (never its
	// volume). Called after Stop when the notebook record is deleted, so a
	// deleted notebook leaves nothing behind in the runtime.
	// Process/Docker: Stop already removes the process/container.
	// K8s: deletes the StatefulSet (Service is owned by it and GC'd).
	Remove(ctx context.Context, nb *NotebookServer) error

	// DeprovisionVolume permanently removes the backing storage.
	// Bare-metal: removes the host work directory. K8s: deletes the PVC.
	DeprovisionVolume(ctx context.Context, vol *NotebookVolume) error
}
