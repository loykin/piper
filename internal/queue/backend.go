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
	// Resume takes over a step an earlier server process dispatched: it still
	// runs, has ended, or is gone. Whatever is found comes back as the step's
	// result, like for a dispatched one. It must not block: the queue calls it
	// under its lock, so that a cancel always finds the step taken over.
	Resume(task *proto.Task)
}

// CancelableBackend is implemented by active backends that can stop in-flight
// work for a run, such as deleting Kubernetes Jobs.
type CancelableBackend interface {
	ExecutionBackend
	CancelRun(ctx context.Context, runID string) error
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
