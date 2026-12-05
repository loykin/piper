package viewer

import "context"

// Repository persists viewers. Every lookup and write by id is scoped to
// projectID; another project's id reads as missing. ListExpired and
// MarkStaleFailed are installation-wide background scans; the rows they
// return carry ProjectID.
type Repository interface {
	Create(ctx context.Context, v *Viewer) error
	Get(ctx context.Context, projectID, id string) (*Viewer, error)
	List(ctx context.Context, projectID string) ([]*Viewer, error)
	// FindRunning returns an existing running viewer for the same artifact+type, or nil.
	FindRunning(ctx context.Context, projectID, runID, stepName, artifact, typ string) (*Viewer, error)
	UpdateStatus(ctx context.Context, projectID, id string, status Status, endpoint string, pid int, workDir string) error
	ListExpired(ctx context.Context) ([]*Viewer, error)
	// MarkStaleFailed marks all starting/running viewers as failed (called on server startup).
	MarkStaleFailed(ctx context.Context) error
	Delete(ctx context.Context, projectID, id string) error
}
