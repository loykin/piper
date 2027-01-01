-- +goose Up
-- How far the deletion of a run is (run.Deletion*): '' is whole, 'files' and
-- 'run' have something left to delete.
ALTER TABLE runs ADD COLUMN deletion TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN files_deleted_at TIMESTAMPTZ;
CREATE INDEX idx_runs_deleting ON runs(project_id, id) WHERE deletion IN ('files', 'run');
-- Metrics and MLflow events go with their run now. These are of runs deleted before.
DELETE FROM run_metrics WHERE NOT EXISTS (SELECT 1 FROM runs WHERE runs.project_id=run_metrics.project_id AND runs.id=run_metrics.run_id);
DELETE FROM integration_outbox_events WHERE NOT EXISTS (SELECT 1 FROM runs WHERE runs.project_id=integration_outbox_events.project_id AND runs.id=integration_outbox_events.aggregate_id);
