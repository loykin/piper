package notebook

import (
	"context"
	"time"

	"github.com/loykin/piper/internal/history"
)

// Repository is the persistence interface for NotebookServer records.
type Repository interface {
	Create(ctx context.Context, nb *NotebookServer) error
	Get(ctx context.Context, projectID, name string) (*NotebookServer, error)
	GetByVolumeID(ctx context.Context, projectID, volumeID string) (*NotebookServer, error)
	// SetRuntime records what Driver.Start assigned (runtime_id, work_dir,
	// endpoint, token) on the row the manager wrote before starting. It never
	// touches status, which the runtime may already have reported; endpoint
	// and token stay cleared when that report ended the run (stopped/failed).
	// It returns ErrNotFound when the row is gone (deleted during Start).
	SetRuntime(ctx context.Context, nb *NotebookServer) error
	// ApplyStatusReport writes what a runtime observed, column by column:
	// status and reason when r.Status is set, and each non-empty field of
	// endpoint, work_dir, token, pid and env. Columns the report does not
	// carry are left as they are. The write applies only when runtimeID owns
	// the row (runtimeID empty, the row's runtime_id empty, or equal);
	// otherwise it returns ErrRuntimeMismatch. It returns the status the row
	// had before the write and the row's volume ID, and ErrNotFound when the
	// row is gone.
	ApplyStatusReport(ctx context.Context, projectID, name, runtimeID string, r StatusReport) (previousStatus, volumeID string, err error)
	// SetStatus sets status and the reason for it ("" when there is none).
	SetStatus(ctx context.Context, projectID, name, status, reason string) error
	// MarkStopping sets status stopping and clears the reason, only while
	// the notebook is live (provisioning, starting or running). A stopped or
	// failed notebook keeps its status and reason.
	MarkStopping(ctx context.Context, projectID, name string) error
	// List returns notebooks for projectID, newest first. limit 0 means no
	// limit; offset is only meaningful when limit > 0.
	List(ctx context.Context, projectID string, limit, offset int) ([]*NotebookServer, error)
	// Count returns the total number of notebooks for projectID, ignoring
	// limit/offset.
	Count(ctx context.Context, projectID string) (int, error)
	// Delete removes the notebook row. It records no history: the notebook's
	// last run was recorded when it ended (FinishRun).
	Delete(ctx context.Context, projectID, name string) error
	// StartRun marks the notebook starting and stamps started_at with the
	// current time: a new run begins (restart).
	StartRun(ctx context.Context, projectID, name string) error
	// FinishRun ends the current run: it sets status (stopped or failed) and
	// reason, clears the live connection fields, and records the run in
	// notebook_history — all in one transaction, and only if the notebook
	// was not already stopped or failed. A run has one history row: if the
	// runtime revived it on its own (K8s restarting a crashed container)
	// and it ends again, its row is updated to the latest end. finished reports whether this call
	// ended the run, so a run reported ended twice (Delete's stop racing the
	// driver's own report) is recorded once.
	FinishRun(ctx context.Context, projectID, name, status, reason string) (finished bool, err error)
	// ListHistory returns the history rows of projectID that match f, most
	// recently ended first.
	ListHistory(ctx context.Context, projectID string, f history.Filter) ([]*NotebookHistory, error)
	// CountHistory returns the number of history rows of projectID that
	// match f's name, ignoring its limit and offset.
	CountHistory(ctx context.Context, projectID string, f history.Filter) (int, error)
	// PurgeHistoryBefore deletes notebook_history rows whose stopped_at is
	// strictly before cutoff, across all projects, and returns the number of
	// rows removed. Used by the retention.TTLPurge job.
	PurgeHistoryBefore(ctx context.Context, cutoff time.Time) (int64, error)
}
