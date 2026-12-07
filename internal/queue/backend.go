package queue

import (
	"context"

	"github.com/loykin/piper/internal/proto"
)

// The queue's side of dispatch: the contract an execution backend
// implements. The runtime backends (internal/pipelinedispatch) implement it
// and the composition root (internal/execplane) hands one to SetBackend, so
// the queue never depends on a runtime driver
// (docs/playbooks/backend/package-layout.md#driver-import-rule).

// ExecutionBackend sends a runnable task to an execution environment.
//
// Backend implementations decide where a task runs. They must not own
// orchestration policy such as retry, dependency skip, or run finalization.
type ExecutionBackend interface {
	Dispatch(ctx context.Context, task *proto.Task) error
}

// CancelableBackend is implemented by active backends that can stop in-flight
// work for a run, such as deleting Kubernetes Jobs.
type CancelableBackend interface {
	ExecutionBackend
	CancelRun(ctx context.Context, runID string) error
}

// TaskOwner reports the worker selected by an active backend for a task.
// It lets the queue validate worker-originated completion without owning
// backend placement details.
type TaskOwner interface {
	OwnerForTask(taskID string) string
	ReleaseTask(taskID string)
}

// RunOwner releases backend-side placement state once a run is terminal.
type RunOwner interface {
	ReleaseRun(runID string)
}

// DispatchError is returned by ExecutionBackend.Dispatch to distinguish
// retryable infrastructure failures (e.g. worker busy) from permanent ones.
// A retryable error puts the task back to ready without consuming a retry attempt.
type DispatchError struct {
	Retryable bool
	Err       error
}

func (e *DispatchError) Error() string { return e.Err.Error() }
func (e *DispatchError) Unwrap() error { return e.Err }
