package execplane

import (
	"context"
	"errors"
	"log/slog"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/workloadlog"
)

// stepLog says how the log of the step's attempt s.Attempts is read: the stored
// file if there is one, else the runtime's own log.
func (p *App) stepLog(ctx context.Context, s *run.Step) (read workloadlog.Read, stored bool, err error) {
	key := objectkey.StepLog(s.ProjectID, s.RunID, s.StepName, s.Attempts)
	files, err := storage.ListPath(ctx, p.store, key)
	if err != nil {
		return nil, false, err
	}
	if len(files) > 0 {
		return func(ctx context.Context, _ string, _ bool, emit func(workloadlog.Line) error) error {
			return readStoredLog(ctx, p.store, key, emit)
		}, true, nil
	}
	step := proto.StepAttempt{ProjectID: s.ProjectID, RunID: s.RunID, StepName: s.StepName, Attempt: s.Attempts}
	return func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
		return p.liveStepLogs.Logs(ctx, step, cursor, follow, emit)
	}, false, nil
}

func readStoredLog(ctx context.Context, store storage.Store, key string, emit func(workloadlog.Line) error) error {
	file, err := store.Get(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	return workloadlog.ReadStored(file, emit)
}

// persistLogMetrics writes the PIPER_METRIC lines in the stored log of the
// attempt a result is for, with the lines' own times.
func persistLogMetrics(ctx context.Context, store storage.Store, stats *statsstore.Store, publisher event.Publisher, result proto.TaskResult) {
	runID, stepName, err := queue.SplitTaskID(result.TaskID)
	if err != nil {
		return
	}
	var rows []statsstore.MetricPoint
	key := objectkey.StepLog(result.ProjectID, runID, stepName, max(result.Attempt, 1))
	if err := readStoredLog(ctx, store, key, func(l workloadlog.Line) error {
		if key, value, ok := parseMetricLine(l.Text); ok {
			rows = append(rows, statsstore.MetricPoint{ProjectID: result.ProjectID, RunID: runID, StepName: stepName, Key: key, Value: value, Ts: l.Ts})
		}
		return nil
	}); err != nil && !errors.Is(err, storage.ErrNotFound) {
		slog.Warn("reading metrics from the step's log failed", "task_id", result.TaskID, "err", err)
	}
	if err := appendMetrics(ctx, stats, publisher, rows); err != nil {
		slog.Warn("pipeline metrics persist failed", "task_id", result.TaskID, "err", err)
	}
}
