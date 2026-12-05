-- +goose Up
-- Runs and schedules reference a pipeline template version by id instead of
-- carrying a rewritten copy of its YAML (docs/design/project-isolation.md
-- §2.2). No data migration before release (ADR 0008): schedules is rebuilt
-- empty.

-- A run outlives its version, so this is not a foreign key. Empty for a run
-- started from raw YAML.
ALTER TABLE runs ADD COLUMN template_version_id TEXT NOT NULL DEFAULT '';

-- A schedule holds exactly one of pipeline_yaml (raw) or
-- template_version_id. The version reference is a foreign key without an
-- ON DELETE action, so deleting a version a schedule uses fails; a project
-- delete cascades both tables in one statement.
DROP INDEX IF EXISTS idx_schedules_template_version;
DROP INDEX IF EXISTS idx_schedules_next_run;
DROP TABLE schedules;
CREATE TABLE schedules (
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id                  TEXT NOT NULL,
    name                TEXT NOT NULL,
    pipeline_yaml       TEXT NOT NULL DEFAULT '',
    template_version_id TEXT,
    schedule_type       TEXT NOT NULL DEFAULT 'cron',
    cron_expr           TEXT NOT NULL DEFAULT '',
    params_json         TEXT NOT NULL DEFAULT '{}',
    enabled             INTEGER NOT NULL DEFAULT 1,
    max_runs            INTEGER NOT NULL DEFAULT 0,
    last_run_at         DATETIME,
    next_run_at         DATETIME NOT NULL,
    created_at          DATETIME NOT NULL,
    updated_at          DATETIME NOT NULL,
    PRIMARY KEY (project_id, id),
    FOREIGN KEY (project_id, template_version_id) REFERENCES pipeline_templates(project_id, id),
    CHECK ((template_version_id IS NULL) <> (pipeline_yaml = ''))
);
CREATE INDEX idx_schedules_next_run ON schedules(project_id, enabled, next_run_at);
CREATE INDEX idx_schedules_template_version ON schedules (project_id, template_version_id);

-- +goose Down
DROP INDEX IF EXISTS idx_schedules_template_version;
DROP INDEX IF EXISTS idx_schedules_next_run;
DROP TABLE schedules;
CREATE TABLE schedules (
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id                  TEXT NOT NULL,
    name                TEXT NOT NULL,
    pipeline_yaml       TEXT NOT NULL,
    schedule_type       TEXT NOT NULL DEFAULT 'cron',
    cron_expr           TEXT NOT NULL DEFAULT '',
    params_json         TEXT NOT NULL DEFAULT '{}',
    enabled             INTEGER NOT NULL DEFAULT 1,
    last_run_at         DATETIME,
    next_run_at         DATETIME NOT NULL,
    created_at          DATETIME NOT NULL,
    updated_at          DATETIME NOT NULL,
    template_id         TEXT NOT NULL DEFAULT '',
    template_version_id TEXT NOT NULL DEFAULT '',
    max_runs            INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, id)
);
CREATE INDEX idx_schedules_next_run ON schedules(project_id, enabled, next_run_at);
CREATE INDEX idx_schedules_template_version ON schedules (project_id, template_version_id);
ALTER TABLE runs DROP COLUMN template_version_id;
