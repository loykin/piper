package notebook

import (
	"context"
	"time"

	"github.com/loykin/piper/internal/listing"
)

// ServerFilter constrains a List of notebook servers.
type ServerFilter struct {
	VolumeID string // "" is any
	listing.Query
}

// Repository is the persistence interface for NotebookServer records.
type Repository interface {
	Create(ctx context.Context, nb *NotebookServer) error
	Get(ctx context.Context, projectID, name string) (*NotebookServer, error)
	GetByVolumeID(ctx context.Context, projectID, volumeID string) (*NotebookServer, error)
	// SetRuntime records what Driver.Start assigned (work_dir, endpoint,
	// token, env) on the row the manager wrote before starting. It never
	// touches status, which the runtime may already have reported. They are the
	// run's until the next start: a failed notebook on K8s may run again at the
	// same address with the same token.
	// It returns ErrNotFound when the row is gone (deleted during Start).
	SetRuntime(ctx context.Context, nb *NotebookServer) error
	// ApplyStatusReport writes the status a runtime observed and its reason, and
	// nothing else. It returns the status the row had before the write, and
	// ErrNotFound when the row is gone.
	ApplyStatusReport(ctx context.Context, projectID, name string, r StatusReport) (previousStatus string, err error)
	// SetStatus sets status and the reason for it ("" when there is none).
	SetStatus(ctx context.Context, projectID, name, status, reason string) error
	// List returns notebooks for projectID, newest first.
	List(ctx context.Context, projectID string, f ServerFilter) (listing.Page[*NotebookServer], error)
	// Delete removes the notebook row. It records no history: the notebook's
	// last run was recorded when it ended (FinishRun).
	Delete(ctx context.Context, projectID, name string) error
	// StartRun marks the notebook starting and stamps started_at with the
	// current time: a new run begins (restart).
	StartRun(ctx context.Context, projectID, name string) error
	// FinishRun ends the current run: it sets status (stopped or failed) and
	// reason, and records the run in
	// notebook_history — all in one transaction, and only if the notebook
	// was not already stopped or failed. A run has one history row: if the
	// runtime revived it on its own (K8s restarting a crashed container)
	// and it ends again, its row is updated to the latest end. finished reports whether this call
	// ended the run, so a run reported ended twice (Delete's stop racing the
	// driver's own report) is recorded once.
	FinishRun(ctx context.Context, projectID, name, status, reason string) (finished bool, err error)
	// ListHistory returns the history rows of projectID that match q, most
	// recently ended first.
	ListHistory(ctx context.Context, projectID string, q listing.Query) (listing.Page[*NotebookHistory], error)
	// PurgeHistoryBefore deletes notebook_history rows whose stopped_at is
	// strictly before cutoff, across all projects, and returns the number of
	// rows removed. Used by the retention.TTLPurge job.
	PurgeHistoryBefore(ctx context.Context, cutoff time.Time) (int64, error)
}
