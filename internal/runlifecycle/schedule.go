package runlifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/schedule"
)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// errNeverFires is a well-formed cron expression with no fire time, such as
// "0 0 31 2 *".
var errNeverFires = errors.New("it never fires")

// NextScheduleTime computes the next fire time, in UTC, for a cron
// expression after from. An expression that does not parse or never fires is
// an error. Exported for member_project.go's schedule.HandlerDeps/
// template.HandlerDeps wiring (NextTime).
func NextScheduleTime(expr string, from time.Time) (time.Time, error) {
	s, err := cronParser.Parse(expr)
	if err != nil {
		return time.Time{}, err
	}
	next := s.Next(from.UTC())
	if next.IsZero() {
		return time.Time{}, errNeverFires
	}
	return next, nil
}

// maxBackfillRuns is how many runs one backfill may start.
const maxBackfillRuns = 1000

// backfillTicks returns the times cronExpr fires in [from, to] (both ends
// included) and the first one after to. More than maxBackfillRuns is the
// caller's error.
func backfillTicks(cronExpr string, from, to time.Time) (ticks []time.Time, after time.Time, err error) {
	tick, err := NextScheduleTime(cronExpr, from.Add(-time.Nanosecond))
	for err == nil && !tick.After(to) {
		if len(ticks) == maxBackfillRuns {
			return nil, time.Time{}, pipeline.InvalidRunInput(fmt.Errorf("backfill range creates more than %d runs; choose a shorter one", maxBackfillRuns))
		}
		ticks = append(ticks, tick)
		tick, err = NextScheduleTime(cronExpr, tick)
	}
	return ticks, tick, err
}

// BackfillSchedule creates runs for every cron tick a schedule would have
// fired in [from, to] (both ends included). A range over maxBackfillRuns is
// refused before any run starts; one with no tick returns an empty list.
// HTTP-triggered (schedule.Handler's backfill route), not cron-triggered. A
// run's part of operationID is its tick (startOnce).
func (m *Manager) BackfillSchedule(ctx context.Context, projectID, id string, from, to time.Time, operationID string) ([]string, error) {
	sc, err := m.deps.ScheduleRepo.Get(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if sc == nil {
		return nil, pipeline.InvalidRunInput(fmt.Errorf("schedule %q not found", id))
	}
	if sc.ScheduleType != schedule.TypeCron {
		return nil, pipeline.InvalidRunInput(errors.New("backfill requires a cron schedule"))
	}
	ticks, after, err := backfillTicks(sc.CronExpr, from, to)
	if err != nil {
		return nil, err
	}
	yamlText, err := m.pipelineText(ctx, sc.ProjectID, sc.PipelineYAML, sc.VersionID)
	if err != nil {
		return nil, err
	}
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		return nil, pipeline.InvalidRunInput(fmt.Errorf("parse: %w", err))
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return nil, pipeline.InvalidRunInput(fmt.Errorf("build dag: %w", err))
	}
	var params map[string]any
	if sc.ParamsJSON != "" {
		if err := json.Unmarshal([]byte(sc.ParamsJSON), &params); err != nil {
			return nil, err
		}
	}

	runIDs := make([]string, 0, len(ticks))
	for i, scheduledAt := range ticks {
		intervalEnd := after
		if i+1 < len(ticks) {
			intervalEnd = ticks[i+1]
		}
		runID, err := m.startOnce(ctx, sc.ProjectID, operationID, scheduledAt.Format(time.RFC3339), func(runID string) error {
			_, err := m.StartRun(ctx, pl, dag, StartRunOptions{
				RunID:      runID,
				ProjectID:  sc.ProjectID,
				ScheduleID: sc.ID,
				Params:     params,
				Vars: proto.BuiltinVars{
					ScheduledAt:     &scheduledAt,
					DataIntervalEnd: &intervalEnd,
				},
				YAML:              yamlText,
				TemplateVersionID: sc.VersionID,
			})
			return err
		})
		if err != nil {
			return nil, err
		}
		runIDs = append(runIDs, runID)
	}
	return runIDs, nil
}

// ScheduleFired is the FireFunc passed to the in-memory Scheduler.
// Reads fresh state from DB on every call so the Scheduler holds no sc copies.
func (m *Manager) ScheduleFired(ctx context.Context, projectID, scheduleID string) {
	sc, err := m.deps.ScheduleRepo.Get(ctx, projectID, scheduleID)
	if err != nil || sc == nil {
		slog.Warn("scheduler: schedule not found", "id", scheduleID, "err", err)
		return
	}
	if !sc.Enabled {
		slog.Info("scheduler: stale callback ignored for disabled schedule", "id", scheduleID)
		return
	}

	now := time.Now().UTC()
	slog.Info("scheduler: fired", "schedule_id", sc.ID, "type", sc.ScheduleType, "planned_at", sc.NextRunAt, "now", now)

	switch sc.ScheduleType {
	case "cron":
		plannedAt := sc.NextRunAt
		next, err := NextScheduleTime(sc.CronExpr, now)
		if err != nil {
			slog.Warn("scheduler: invalid cron expression, disabling", "id", scheduleID, "err", err)
			_ = m.deps.ScheduleRepo.SetEnabled(ctx, projectID, scheduleID, false)
			m.deps.Scheduler.Remove(scheduleID)
			return
		}

		// Misfire: planned tick predates this process start — decide fire or skip.
		if plannedAt.Before(m.deps.StartedAt) {
			switch m.deps.MisfirePolicy {
			case "skip":
				slog.Info("scheduler: misfire skipped (policy=skip)", "id", scheduleID, "planned_at", plannedAt)
				if ok, err := m.deps.ScheduleRepo.AdvanceNextRun(ctx, projectID, scheduleID, plannedAt, next); !ok || err != nil {
					slog.Warn("scheduler: AdvanceNextRun failed or lost race", "id", scheduleID, "err", err)
				}
				return
			default: // run_once
				grace := m.deps.MisfireGracePeriod
				if grace > 0 && now.Sub(plannedAt) > grace {
					slog.Info("scheduler: misfire outside grace period, skipping", "id", scheduleID, "planned_at", plannedAt, "grace", grace)
					if ok, err := m.deps.ScheduleRepo.AdvanceNextRun(ctx, projectID, scheduleID, plannedAt, next); !ok || err != nil {
						slog.Warn("scheduler: AdvanceNextRun failed or lost race", "id", scheduleID, "err", err)
					}
					return
				}
			}
		}
		if plannedAt.After(now) {
			slog.Info("scheduler: stale callback ignored for future tick", "id", scheduleID, "planned_at", plannedAt, "now", now)
			return
		}

		// Atomic claim: disabled/deleted/modified/already-claimed → false
		claimed, err := m.deps.ScheduleRepo.ClaimRun(ctx, projectID, scheduleID, plannedAt, now, next)
		if err != nil {
			slog.Warn("scheduler: ClaimRun error", "id", scheduleID, "err", err)
			return
		}
		if !claimed {
			slog.Info("scheduler: tick already claimed or schedule changed, skipping", "id", scheduleID, "planned_at", plannedAt)
			return
		}

		m.fireSchedule(ctx, sc, proto.BuiltinVars{
			ScheduledAt:     &plannedAt,
			DataIntervalEnd: &next,
		})

	case "once", "immediate":
		scheduledAt := sc.NextRunAt
		claimed, err := m.deps.ScheduleRepo.ClaimOneShotRun(ctx, projectID, scheduleID, scheduledAt, now)
		if err != nil {
			slog.Warn("scheduler: ClaimOneShotRun error", "id", scheduleID, "err", err)
			return
		}
		if !claimed {
			slog.Info("scheduler: one-shot already claimed or disabled, skipping", "id", scheduleID)
			return
		}
		m.fireSchedule(ctx, sc, proto.BuiltinVars{ScheduledAt: &scheduledAt})
	}
}

// fireSchedule parses the pipeline (the schedule's raw YAML or its template
// version's) and starts the run. Called from a goroutine.
func (m *Manager) fireSchedule(ctx context.Context, sc *schedule.Schedule, vars proto.BuiltinVars) {
	yamlText, err := m.pipelineText(ctx, sc.ProjectID, sc.PipelineYAML, sc.VersionID)
	if err != nil {
		slog.Warn("load schedule pipeline failed", "schedule_id", sc.ID, "err", err)
		return
	}
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		slog.Warn("parse schedule pipeline failed", "schedule_id", sc.ID, "err", err)
		return
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		slog.Warn("build schedule dag failed", "schedule_id", sc.ID, "err", err)
		return
	}

	var params map[string]any
	if sc.ParamsJSON != "" {
		if err := json.Unmarshal([]byte(sc.ParamsJSON), &params); err != nil {
			slog.Warn("parse schedule params failed", "schedule_id", sc.ID, "err", err)
		}
	}

	opts := StartRunOptions{
		ProjectID:  sc.ProjectID,
		ScheduleID: sc.ID,
		Params:     params,
		Vars:       vars,
		YAML:       yamlText,

		TemplateVersionID: sc.VersionID,
	}
	delays := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}
	var lastErr error
	for attempt := 0; attempt <= len(delays); attempt++ {
		if attempt > 0 {
			time.Sleep(delays[attempt-1])
			slog.Info("scheduler: retrying run creation", "schedule_id", sc.ID, "attempt", attempt+1)
		}
		runID, err := m.StartRun(ctx, pl, dag, opts)
		if err == nil {
			return
		}
		if runID != "" {
			// The tick has its run, and it failed; another try would be a second run.
			slog.Warn("scheduler: run failed to start", "schedule_id", sc.ID, "run_id", runID, "err", err)
			return
		}
		lastErr = err
	}
	slog.Error("scheduler: run creation failed after retries", "schedule_id", sc.ID, "err", lastErr)
}
