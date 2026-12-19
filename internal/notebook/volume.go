package notebook

import (
	"context"
	"time"
)

const (
	VolumeStatusBound    = "bound"    // attached to a live server record
	VolumeStatusReleased = "released" // server deleted, data preserved, recoverable
)

// NotebookVolume represents persistent storage for a Jupyter notebook server.
// It exists independently of NotebookServer, analogous to a Kubernetes PersistentVolume.
type NotebookVolume struct {
	ProjectID string    `db:"project_id"`
	ID        string    `db:"id"`
	Label     string    `db:"label"`
	WorkDir   string    `db:"work_dir"`
	Status    string    `db:"status"`
	RuntimeID string    `db:"runtime_id"` // execution ownership; empty for network storage (e.g. K8s CSI)
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// NotebookVolumeResponse is the API shape of a notebook volume, built only
// by NewNotebookVolumeResponses.
type NotebookVolumeResponse struct {
	ProjectID string    `json:"project_id"`
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	WorkDir   string    `json:"work_dir"`
	Status    string    `json:"status"`
	RuntimeID string    `json:"runtime_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewNotebookVolumeResponses maps volumes to their wire representation;
// never nil.
func NewNotebookVolumeResponses(vols []*NotebookVolume) []NotebookVolumeResponse {
	out := make([]NotebookVolumeResponse, 0, len(vols))
	for _, v := range vols {
		out = append(out, NotebookVolumeResponse(*v))
	}
	return out
}

// VolumeRepository is the persistence interface for NotebookVolume records.
// Every lookup and write by id is scoped to projectID; another project's id
// reads as missing.
type VolumeRepository interface {
	Create(ctx context.Context, v *NotebookVolume) error
	Get(ctx context.Context, projectID, id string) (*NotebookVolume, error)
	// List returns volumes for projectID, newest first. limit 0 means no
	// limit (return everything); offset is only meaningful when limit > 0.
	List(ctx context.Context, projectID string, limit, offset int) ([]*NotebookVolume, error)
	// Count returns the total number of volumes for projectID, ignoring
	// limit/offset.
	Count(ctx context.Context, projectID string) (int, error)
	SetStatus(ctx context.Context, projectID, id, status string) error
	// SetWorkDir records where the volume's storage lives. It returns
	// ErrNotFound when the row is gone.
	SetWorkDir(ctx context.Context, projectID, id, workDir string) error
	// SetRuntimeID records the runtime the volume's notebook was started
	// on. It returns ErrNotFound when the row is gone.
	SetRuntimeID(ctx context.Context, projectID, id, runtimeID string) error
	Delete(ctx context.Context, projectID, id string) error
}
