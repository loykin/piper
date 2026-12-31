-- +goose Up
-- When the runs of a project are deleted, in days after their end: NULL follows
-- the installation, 0 is never. deleted_* is the last pass that deleted something
-- or failed; the next one writes over it.
CREATE TABLE project_retention (
    project_id    TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    files_days    INTEGER,
    run_days      INTEGER,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ,
    deleted_at    TIMESTAMPTZ,
    deleted_files INTEGER NOT NULL DEFAULT 0,
    deleted_runs  INTEGER NOT NULL DEFAULT 0,
    failed        BOOLEAN NOT NULL DEFAULT FALSE
);
