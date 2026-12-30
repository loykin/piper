-- +goose Up
-- The charts people arranged for an experiment. An experiment without a row shows
-- the default ones. The name is a tag: an experiment is no row of its own.
CREATE TABLE experiment_charts (
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    experiment  TEXT NOT NULL,
    charts_json TEXT NOT NULL,
    revision    TEXT NOT NULL,
    updated_by  TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, experiment)
);
