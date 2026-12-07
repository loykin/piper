// Package pipelinedispatch holds the execution backends that run dispatched
// pipeline tasks on a runtime; each implements queue.ExecutionBackend.
package pipelinedispatch

import (
	"context"
	"log/slog"

	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
)

// LocalBackend dispatches tasks to an in-process agent.
// OnComplete is called with the TaskResult after each task finishes.
type LocalBackend struct {
	agent      *agent.Runner
	OnComplete func(ctx context.Context, result proto.TaskResult) error
}

// Dispatch starts task execution asynchronously.
func (b *LocalBackend) Dispatch(ctx context.Context, task *proto.Task) error {
	go func() {
		result := b.agent.Run(ctx, task)
		if b.OnComplete != nil {
			if err := b.OnComplete(context.Background(), result); err != nil {
				slog.Warn("local backend complete callback failed", "task_id", task.ID, "err", err)
			}
		}
	}()
	return nil
}

var _ queue.ExecutionBackend = (*LocalBackend)(nil)
