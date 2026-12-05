-- +goose Up
-- Viewers belong to their project and go with it
-- (docs/design/project-isolation.md §4, A10): project delete stops the
-- project's viewers, and the project row's delete removes their rows
-- through this foreign key. SQLite cannot add a REFERENCES clause with
-- ALTER TABLE, so the table is rebuilt as in 00047.
CREATE TABLE viewers_v2 (
    id            TEXT PRIMARY KEY,
    project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    type          TEXT NOT NULL,
    run_id        TEXT NOT NULL,
    step_name     TEXT NOT NULL,
    artifact      TEXT NOT NULL,
    status        TEXT NOT NULL,
    endpoint      TEXT NOT NULL DEFAULT '',
    pid           INTEGER NOT NULL DEFAULT 0,
    work_dir      TEXT NOT NULL DEFAULT '',
    created_at    DATETIME NOT NULL,
    updated_at    DATETIME NOT NULL,
    expires_at    DATETIME
);
INSERT INTO viewers_v2
SELECT id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at
FROM viewers;
DROP TABLE viewers;
ALTER TABLE viewers_v2 RENAME TO viewers;
CREATE INDEX IF NOT EXISTS idx_viewers_project ON viewers(project_id);
CREATE INDEX IF NOT EXISTS idx_viewers_run     ON viewers(project_id, run_id, step_name, artifact);

-- +goose Down
CREATE TABLE viewers_v2 (
    id            TEXT PRIMARY KEY,
    project_id    TEXT NOT NULL DEFAULT '',
    type          TEXT NOT NULL,
    run_id        TEXT NOT NULL,
    step_name     TEXT NOT NULL,
    artifact      TEXT NOT NULL,
    status        TEXT NOT NULL,
    endpoint      TEXT NOT NULL DEFAULT '',
    pid           INTEGER NOT NULL DEFAULT 0,
    work_dir      TEXT NOT NULL DEFAULT '',
    created_at    DATETIME NOT NULL,
    updated_at    DATETIME NOT NULL,
    expires_at    DATETIME
);
INSERT INTO viewers_v2
SELECT id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at
FROM viewers;
DROP TABLE viewers;
ALTER TABLE viewers_v2 RENAME TO viewers;
CREATE INDEX IF NOT EXISTS idx_viewers_project ON viewers(project_id);
CREATE INDEX IF NOT EXISTS idx_viewers_run     ON viewers(project_id, run_id, step_name, artifact);
