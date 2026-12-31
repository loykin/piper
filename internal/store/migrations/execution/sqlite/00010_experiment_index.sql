-- +goose Up
-- The page of an experiment reads its runs, and polls.
CREATE INDEX idx_runs_experiment ON runs(project_id, experiment, started_at);
