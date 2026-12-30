-- +goose Up
CREATE TABLE run_requests (
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    id                  TEXT NOT NULL,
    template_version_id TEXT NOT NULL,
    template_name       TEXT NOT NULL,
    template_version    INTEGER NOT NULL,
    experiment          TEXT NOT NULL DEFAULT '',
    runs_json           TEXT NOT NULL,
    status              TEXT NOT NULL,
    error               TEXT NOT NULL DEFAULT '',
    run_ids_json        TEXT NOT NULL DEFAULT '[]',
    requested_by        TEXT NOT NULL DEFAULT '',
    client_id           TEXT NOT NULL DEFAULT '',
    idempotency_key     TEXT NOT NULL DEFAULT '',
    decided_by          TEXT NOT NULL DEFAULT '',
    decided_at          TIMESTAMPTZ NULL,
    created_at          TIMESTAMPTZ NOT NULL,
    updated_at          TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, id)
);
CREATE INDEX idx_run_requests_status ON run_requests(status);
CREATE UNIQUE INDEX idx_run_requests_idempotency
    ON run_requests(project_id, requested_by, idempotency_key)
    WHERE idempotency_key <> '';
