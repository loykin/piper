-- +goose Up
-- When the runs of a project are deleted, in days after their end: NULL follows
-- the installation, 0 is never.
CREATE TABLE project_retention (
    project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    files_days INTEGER,
    run_days   INTEGER
);
