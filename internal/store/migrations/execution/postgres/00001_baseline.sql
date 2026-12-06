-- +goose Up
-- Execution-plane baseline (docs/design/control-execution-split.md §2): the
-- execution plane's own projects row and every project-owned table. No table
-- here references a control-plane table, so this set and the control set can
-- share one Postgres database.

-- projects is this execution plane's anchor for a project: the parent of
-- every project-owned row and the input of the project token (created_at).
-- Name, description and owner live only in the control plane's
-- project_directory.
CREATE TABLE projects (
    id         TEXT PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE runs (
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id                  TEXT NOT NULL,
    schedule_id         TEXT NOT NULL DEFAULT '',
    pipeline_name       TEXT NOT NULL,
    status              TEXT NOT NULL,
    started_at          TIMESTAMPTZ NOT NULL,
    ended_at            TIMESTAMPTZ,
    scheduled_at        TIMESTAMPTZ,
    pipeline_yaml       TEXT NOT NULL DEFAULT '',
    params_json         TEXT NOT NULL DEFAULT '{}',
    experiment          TEXT NOT NULL DEFAULT '',
    created_by          TEXT NOT NULL DEFAULT '',
    template_version_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, id)
);
CREATE INDEX idx_runs_schedule ON runs(project_id, schedule_id);
CREATE INDEX idx_runs_started_at ON runs(project_id, started_at DESC);
CREATE INDEX idx_runs_ended_at ON runs(project_id, ended_at);

CREATE TABLE steps (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    run_id     TEXT NOT NULL,
    step_name  TEXT NOT NULL,
    status     TEXT NOT NULL,
    started_at TIMESTAMPTZ,
    ended_at   TIMESTAMPTZ,
    error      TEXT,
    attempts   INTEGER DEFAULT 0,
    PRIMARY KEY (project_id, run_id, step_name)
);
CREATE INDEX idx_steps_run ON steps(project_id, run_id);

CREATE TABLE run_submissions (
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    idempotency_key TEXT NOT NULL,
    request_hash    TEXT NOT NULL,
    run_id          TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, idempotency_key)
);
CREATE INDEX idx_run_submissions_run ON run_submissions(project_id, run_id);

CREATE TABLE project_mutations (
    project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    idempotency_key  TEXT NOT NULL,
    request_hash     TEXT NOT NULL,
    response_status  INTEGER NOT NULL DEFAULT 0,
    response_headers BYTEA,
    response_body    BYTEA,
    completed        BOOLEAN NOT NULL DEFAULT FALSE,
    created_at       TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, idempotency_key)
);

CREATE TABLE logs (
    id         BIGSERIAL PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    run_id     TEXT NOT NULL,
    step_name  TEXT NOT NULL,
    ts         TIMESTAMPTZ NOT NULL,
    stream     TEXT NOT NULL,
    line       TEXT NOT NULL,
    event_id   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_logs_step ON logs(project_id, run_id, step_name);
CREATE INDEX idx_logs_retention ON logs(ts, id);
CREATE UNIQUE INDEX idx_logs_event_id ON logs(event_id) WHERE event_id <> '';

CREATE TABLE run_metrics (
    id          BIGSERIAL PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    run_id      TEXT NOT NULL,
    step_name   TEXT NOT NULL,
    key         TEXT NOT NULL,
    value       DOUBLE PRECISION NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL,
    event_id    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_run_metrics_run_step ON run_metrics(project_id, run_id, step_name);
CREATE INDEX idx_run_metrics_retention ON run_metrics(recorded_at, id);
CREATE UNIQUE INDEX idx_run_metrics_event_id ON run_metrics(event_id) WHERE event_id <> '';

CREATE TABLE pipeline_templates (
    project_id  TEXT    NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id          TEXT    NOT NULL,
    name        TEXT    NOT NULL,
    version     INTEGER NOT NULL,
    description TEXT    NOT NULL DEFAULT '',
    tags        TEXT    NOT NULL DEFAULT '[]',
    yaml        TEXT    NOT NULL DEFAULT '',
    snapshot_id TEXT    NOT NULL DEFAULT '',
    volume_id   TEXT    NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, id),
    UNIQUE (project_id, name, version)
);
CREATE INDEX idx_pipeline_templates_name       ON pipeline_templates (project_id, name);
CREATE INDEX idx_pipeline_templates_created_at ON pipeline_templates (project_id, created_at DESC);

CREATE TABLE schedules (
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id                  TEXT NOT NULL,
    name                TEXT NOT NULL,
    pipeline_yaml       TEXT NOT NULL DEFAULT '',
    template_version_id TEXT,
    schedule_type       TEXT NOT NULL DEFAULT 'cron',
    cron_expr           TEXT NOT NULL DEFAULT '',
    params_json         TEXT NOT NULL DEFAULT '{}',
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    max_runs            INTEGER NOT NULL DEFAULT 0,
    last_run_at         TIMESTAMPTZ,
    next_run_at         TIMESTAMPTZ NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL,
    updated_at          TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, id),
    FOREIGN KEY (project_id, template_version_id) REFERENCES pipeline_templates(project_id, id),
    CHECK ((template_version_id IS NULL) <> (pipeline_yaml = ''))
);
CREATE INDEX idx_schedules_next_run ON schedules(project_id, enabled, next_run_at);
CREATE INDEX idx_schedules_template_version ON schedules (project_id, template_version_id);

CREATE TABLE services (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    run_id     TEXT NOT NULL DEFAULT '',
    artifact   TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'stopped',
    endpoint   TEXT NOT NULL DEFAULT '',
    pid        INTEGER NOT NULL DEFAULT 0,
    yaml       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    namespace  TEXT NOT NULL DEFAULT '',
    runtime_id TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    reason     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, name)
);

-- service_history and notebook_history are append-only audit logs with no
-- project foreign key: project delete keeps them, retention removes them.
CREATE TABLE service_history (
    id          SERIAL    PRIMARY KEY,
    project_id  TEXT      NOT NULL,
    name        TEXT      NOT NULL,
    run_id      TEXT      NOT NULL DEFAULT '',
    artifact    TEXT      NOT NULL DEFAULT '',
    status      TEXT      NOT NULL DEFAULT '',
    endpoint    TEXT      NOT NULL DEFAULT '',
    namespace   TEXT      NOT NULL DEFAULT '',
    pid         INTEGER   NOT NULL DEFAULT 0,
    yaml        TEXT      NOT NULL DEFAULT '',
    deployed_at TIMESTAMP NOT NULL DEFAULT NOW(),
    stopped_at  TIMESTAMP NOT NULL DEFAULT NOW(),
    created_by  TEXT      NOT NULL DEFAULT '',
    reason      TEXT      NOT NULL DEFAULT ''
);
CREATE INDEX idx_service_history_project ON service_history(project_id, stopped_at);

CREATE TABLE notebook_servers (
    project_id TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       TEXT        NOT NULL,
    status     TEXT        NOT NULL DEFAULT 'stopped',
    env        TEXT        NOT NULL DEFAULT '',
    endpoint   TEXT        NOT NULL DEFAULT '',
    pid        INTEGER     NOT NULL DEFAULT 0,
    work_dir   TEXT        NOT NULL DEFAULT '',
    token      TEXT        NOT NULL DEFAULT '',
    runtime_id TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    volume_id  TEXT        NOT NULL DEFAULT '',
    yaml       TEXT        NOT NULL DEFAULT '',
    created_by TEXT        NOT NULL DEFAULT '',
    reason     TEXT        NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, name)
);

CREATE TABLE notebook_volumes (
    project_id TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id         TEXT        NOT NULL PRIMARY KEY,
    label      TEXT        NOT NULL DEFAULT '',
    work_dir   TEXT        NOT NULL DEFAULT '',
    status     TEXT        NOT NULL DEFAULT 'bound',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    runtime_id TEXT        NOT NULL DEFAULT ''
);
CREATE INDEX idx_notebook_volumes_project ON notebook_volumes(project_id);

CREATE TABLE notebook_history (
    id          SERIAL    PRIMARY KEY,
    project_id  TEXT      NOT NULL,
    name        TEXT      NOT NULL,
    status      TEXT      NOT NULL DEFAULT '',
    env         TEXT      NOT NULL DEFAULT '',
    endpoint    TEXT      NOT NULL DEFAULT '',
    pid         INTEGER   NOT NULL DEFAULT 0,
    work_dir    TEXT      NOT NULL DEFAULT '',
    runtime_id  TEXT      NOT NULL DEFAULT '',
    volume_id   TEXT      NOT NULL DEFAULT '',
    yaml        TEXT      NOT NULL DEFAULT '',
    created_by  TEXT      NOT NULL DEFAULT '',
    deployed_at TIMESTAMP NOT NULL DEFAULT NOW(),
    stopped_at  TIMESTAMP NOT NULL DEFAULT NOW(),
    reason      TEXT      NOT NULL DEFAULT ''
);
CREATE INDEX idx_notebook_history_project ON notebook_history(project_id, stopped_at);

CREATE TABLE kernel_sessions (
    id                 TEXT        NOT NULL,
    project_id         TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    notebook_name      TEXT        NOT NULL,
    notebook_path      TEXT        NOT NULL DEFAULT '',
    jupyter_session_id TEXT        NOT NULL DEFAULT '',
    kernel_id          TEXT        NOT NULL DEFAULT '',
    kernel_name        TEXT        NOT NULL DEFAULT '',
    status             TEXT        NOT NULL DEFAULT 'starting',
    created_by         TEXT        NOT NULL DEFAULT '',
    client_id          TEXT        NOT NULL DEFAULT '',
    last_activity_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    closed_at          TIMESTAMPTZ NULL,
    PRIMARY KEY (project_id, id)
);
CREATE INDEX idx_kernel_sessions_notebook ON kernel_sessions(project_id, notebook_name, created_at);
CREATE INDEX idx_kernel_sessions_status_activity ON kernel_sessions(status, last_activity_at);

CREATE TABLE notebook_executions (
    id                TEXT        NOT NULL,
    project_id        TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    notebook_name     TEXT        NOT NULL,
    notebook_path     TEXT        NOT NULL DEFAULT '',
    result_path       TEXT        NOT NULL DEFAULT '',
    kernel_session_id TEXT        NOT NULL DEFAULT '',
    kind              TEXT        NOT NULL DEFAULT 'notebook',
    status            TEXT        NOT NULL DEFAULT 'queued',
    requested_by      TEXT        NOT NULL DEFAULT '',
    client_id         TEXT        NOT NULL DEFAULT '',
    idempotency_key   TEXT        NOT NULL DEFAULT '',
    request_hash      TEXT        NOT NULL DEFAULT '',
    source_sha256     TEXT        NOT NULL DEFAULT '',
    base_content_hash TEXT        NOT NULL DEFAULT '',
    current_cell      INTEGER     NOT NULL DEFAULT 0,
    total_cells       INTEGER     NOT NULL DEFAULT 0,
    error_code        TEXT        NOT NULL DEFAULT '',
    error_message     TEXT        NOT NULL DEFAULT '',
    output_summary    BYTEA       NULL,
    approved_by       TEXT        NOT NULL DEFAULT '',
    approved_at       TIMESTAMPTZ NULL,
    denied_by         TEXT        NOT NULL DEFAULT '',
    denied_at         TIMESTAMPTZ NULL,
    queued_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at        TIMESTAMPTZ NULL,
    finished_at       TIMESTAMPTZ NULL,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, id)
);
CREATE INDEX idx_notebook_executions_notebook ON notebook_executions(project_id, notebook_name, queued_at);
CREATE INDEX idx_notebook_executions_status ON notebook_executions(status);
CREATE UNIQUE INDEX idx_notebook_executions_idempotency
    ON notebook_executions(project_id, notebook_name, requested_by, idempotency_key)
    WHERE idempotency_key <> '';

CREATE TABLE notebook_execution_policy (
    project_id TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    mcp_policy TEXT        NOT NULL DEFAULT 'approval_required',
    updated_by TEXT        NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id)
);

CREATE TABLE viewers (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    type       TEXT NOT NULL,
    run_id     TEXT NOT NULL,
    step_name  TEXT NOT NULL,
    artifact   TEXT NOT NULL,
    status     TEXT NOT NULL,
    endpoint   TEXT NOT NULL DEFAULT '',
    pid        INTEGER NOT NULL DEFAULT 0,
    work_dir   TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ
);
CREATE INDEX idx_viewers_project ON viewers(project_id);
CREATE INDEX idx_viewers_run     ON viewers(project_id, run_id, step_name, artifact);

CREATE TABLE uploads (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    name       TEXT NOT NULL,
    file_count INTEGER NOT NULL,
    size_bytes BIGINT NOT NULL,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, id),
    UNIQUE (project_id, name)
);

CREATE TABLE credentials (
    project_id        TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name              TEXT        NOT NULL,
    kind              TEXT        NOT NULL,
    endpoint          TEXT        NOT NULL DEFAULT '',
    keys_json         TEXT        NOT NULL DEFAULT '[]',
    disabled          BOOLEAN     NOT NULL DEFAULT FALSE,
    last_used_at      TIMESTAMPTZ NULL,
    last_tested_at    TIMESTAMPTZ NULL,
    last_test_ok      BOOLEAN     NULL,
    last_test_message TEXT        NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, name)
);

CREATE TABLE credential_values (
    project_id TEXT        NOT NULL,
    name       TEXT        NOT NULL,
    version    INTEGER     NOT NULL,
    ciphertext BYTEA       NOT NULL,
    active     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, name, version),
    FOREIGN KEY (project_id, name) REFERENCES credentials(project_id, name) ON DELETE CASCADE
);
CREATE INDEX idx_credential_values_active ON credential_values(project_id, name, active);

CREATE TABLE alert_rules (
    id                TEXT NOT NULL,
    project_id        TEXT NOT NULL,
    name              TEXT NOT NULL,
    source            TEXT NOT NULL,
    event_type        TEXT NOT NULL DEFAULT '',
    when_expr         TEXT NOT NULL DEFAULT '',
    metric_key        TEXT NOT NULL DEFAULT '',
    condition_expr    TEXT NOT NULL DEFAULT '',
    notify_json       TEXT NOT NULL DEFAULT '[]',
    cooldown_seconds  BIGINT NOT NULL,
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    created_by        TEXT NOT NULL DEFAULT '',
    last_matched_at   TIMESTAMPTZ,
    last_attempted_at TIMESTAMPTZ,
    last_success_at   TIMESTAMPTZ,
    last_error        TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, id),
    UNIQUE (project_id, name),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
);
CREATE INDEX idx_alert_rules_enabled ON alert_rules(enabled, project_id);

-- mlflow_integrations.deleted_at keeps an integration row as the FK anchor of
-- its links and outbox events; it is not a general pattern (ADR 0002).
CREATE TABLE mlflow_integrations (
    id                  TEXT        NOT NULL,
    project_id          TEXT        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name                TEXT        NOT NULL,
    tracking_uri        TEXT        NOT NULL,
    credential_ref      TEXT        NOT NULL,
    enabled             BOOLEAN     NOT NULL DEFAULT TRUE,
    is_default          BOOLEAN     NOT NULL DEFAULT FALSE,
    export_pipelines    BOOLEAN     NOT NULL DEFAULT TRUE,
    experiment_template TEXT        NOT NULL DEFAULT '',
    artifact_mode       TEXT        NOT NULL DEFAULT 'reference',
    created_by          TEXT        NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at          TIMESTAMPTZ NULL,
    PRIMARY KEY (project_id, id)
);
CREATE UNIQUE INDEX idx_mlflow_integrations_name ON mlflow_integrations(project_id, name) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX idx_mlflow_integrations_one_default ON mlflow_integrations(project_id) WHERE is_default = TRUE AND deleted_at IS NULL;

CREATE TABLE mlflow_experiment_links (
    integration_id       TEXT        NOT NULL,
    project_id           TEXT        NOT NULL,
    piper_group_key      TEXT        NOT NULL,
    mlflow_experiment_id TEXT        NOT NULL,
    mlflow_name          TEXT        NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (integration_id, project_id, piper_group_key),
    FOREIGN KEY (project_id, integration_id) REFERENCES mlflow_integrations(project_id, id) ON DELETE CASCADE
);

CREATE TABLE mlflow_run_links (
    integration_id       TEXT        NOT NULL,
    project_id           TEXT        NOT NULL,
    source_type          TEXT        NOT NULL,
    source_id            TEXT        NOT NULL,
    mlflow_experiment_id TEXT        NOT NULL DEFAULT '',
    mlflow_run_id        TEXT        NOT NULL DEFAULT '',
    mlflow_run_url       TEXT        NOT NULL DEFAULT '',
    sync_status          TEXT        NOT NULL DEFAULT 'pending',
    last_sequence        BIGINT      NOT NULL DEFAULT 0,
    last_error_code      TEXT        NOT NULL DEFAULT '',
    last_error_message   TEXT        NOT NULL DEFAULT '',
    last_synced_at       TIMESTAMPTZ NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (integration_id, project_id, source_type, source_id),
    FOREIGN KEY (project_id, integration_id) REFERENCES mlflow_integrations(project_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mlflow_run_links_status ON mlflow_run_links(project_id, sync_status, updated_at);

CREATE TABLE integration_outbox_events (
    id               TEXT        NOT NULL PRIMARY KEY,
    integration_id   TEXT        NOT NULL,
    project_id       TEXT        NOT NULL,
    aggregate_type   TEXT        NOT NULL,
    aggregate_id     TEXT        NOT NULL,
    sequence         BIGINT      NOT NULL,
    event_type       TEXT        NOT NULL,
    payload_json     BYTEA       NOT NULL,
    status           TEXT        NOT NULL DEFAULT 'pending',
    attempts         INTEGER     NOT NULL DEFAULT 0,
    next_attempt_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_owner      TEXT        NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ NULL,
    last_error_code  TEXT        NOT NULL DEFAULT '',
    last_error       TEXT        NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_at     TIMESTAMPTZ NULL,
    FOREIGN KEY (project_id, integration_id) REFERENCES mlflow_integrations(project_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX idx_integration_outbox_unique
    ON integration_outbox_events(integration_id, aggregate_type, aggregate_id, sequence, event_type);
CREATE INDEX idx_integration_outbox_claim
    ON integration_outbox_events(integration_id, status, next_attempt_at);
CREATE INDEX idx_integration_outbox_aggregate
    ON integration_outbox_events(integration_id, aggregate_type, aggregate_id, status, sequence);
