package run

import (
	"context"
	"errors"
	"github.com/loykin/piper/internal/listing"
	"time"
)

// ErrIDTaken is Repository.Create's answer when the project already has a
// run with that id.
var ErrIDTaken = errors.New("run id already exists")

// Repository is the persistence interface for Run records.
// Implemented by the SQLite store in internal/store/sqlite.
type Repository interface {
	// Create returns ErrIDTaken when (ProjectID, ID) exists: the primary key
	// decides between concurrent creates.
	Create(ctx context.Context, r *Run) error
	Get(ctx context.Context, projectID, id string) (*Run, error)
	List(ctx context.Context, projectID string, filter RunFilter) (listing.Page[*Run], error)
	ListExperiments(ctx context.Context, projectID string, filter ExperimentFilter) (listing.Page[ExperimentSummary], error)
	// ListPipelines returns the pipelines that have a run with status, "" for
	// any, by name.
	ListPipelines(ctx context.Context, projectID, status string, q listing.Query) (listing.Page[PipelineSummary], error)
	// Rename sets the run's name; for no such run it does nothing.
	Rename(ctx context.Context, projectID, id, name string) error
	// FinalizeStatusCAS is the only write of a terminal status, and
	// Queue.endRunLocked its only caller. It transitions a run to a terminal
	// status (to must be one of StatusSuccess/StatusFailed/StatusCanceled),
	// but only if the row isn't already terminal: a retried write whose earlier attempt already landed, or a
	// second finalize attempt racing the first, gets applied=false (not an
	// error) instead of clobbering whichever terminal status won first.
	FinalizeStatusCAS(ctx context.Context, projectID, id, to string, endedAt *time.Time) (applied bool, err error)
	// ReopenFailed takes a failed run back to running, in one transaction:
	// the run loses its end time and every step that is not done is pending
	// again, without error and times but with its attempts. It applies only
	// to a failed run; for any other, or none, applied is false.
	ReopenFailed(ctx context.Context, projectID, id string) (applied bool, err error)
	Delete(ctx context.Context, projectID, id string) error
	GetLatestSuccessful(ctx context.Context, projectID, pipelineName string) (*Run, error)
	// ListTerminalBefore returns terminal (non-running) runs
	// whose EndedAt is before cutoff, ordered oldest-first. Used by retention
	// cleanup so it only pulls candidates that might actually be expired,
	// instead of the project's entire run history.
	ListTerminalBefore(ctx context.Context, projectID string, cutoff time.Time) ([]*Run, error)
}

// StepRepository is the persistence interface for Step records.
type StepRepository interface {
	Upsert(ctx context.Context, s *Step) error
	// UpsertCAS behaves like Upsert but only overwrites an existing row when
	// s.Attempts is at least the row's current attempts — a lower attempts
	// value means this write is a stale/delayed report for an earlier
	// attempt that a newer attempt has since superseded, so it's silently
	// dropped instead of clobbering the newer result. Returns applied=false
	// (not an error) in that case.
	UpsertCAS(ctx context.Context, s *Step) (applied bool, err error)
	List(ctx context.Context, projectID, runID string) ([]*Step, error)
	DeleteByRun(ctx context.Context, projectID, runID string) error
}
