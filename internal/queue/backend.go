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

// ExecutionBackend runs steps in an execution environment.
//
// Backend implementations decide where a task runs. They must not own
// orchestration policy such as retry, dependency skip, or run finalization.
//
// The queue calls Dispatch and Resume under its lock, so that a cancel always
// finds the step taken over. Neither may block, or report a result before it
// returns.
type ExecutionBackend interface {
	// Dispatch takes over a step to start. An error means only that there is
	// no room for it now; the queue offers it again. A step that cannot start
	// comes back as a failed result.
	Dispatch(task *proto.Task) error
	// Resume takes over a step an earlier server process dispatched: it still
	// runs, has ended, or is gone. Whatever is found comes back as the step's
	// result, like for a dispatched one.
	Resume(task *proto.Task)
	// CancelRun stops every step of the run it took over, one that is still
	// starting included. Nothing is reported for them.
	CancelRun(ctx context.Context, runID string) error
}
