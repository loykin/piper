-- +goose Up
-- A service is a name; its deployments are the rows. number orders them, the
-- newest has the highest: a clock can go back. What was deployed before has no id,
-- and neither has what runs of it.
CREATE TABLE service_deployments (
    project_id TEXT    NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    id         TEXT    NOT NULL,
    number     INTEGER NOT NULL,
    run_id     TEXT    NOT NULL,
    artifact   TEXT    NOT NULL,
    status     TEXT    NOT NULL,
    reason     TEXT    NOT NULL,
    endpoint   TEXT    NOT NULL,
    namespace  TEXT    NOT NULL,
    yaml       TEXT    NOT NULL,
    created_by TEXT    NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, name, id),
    UNIQUE (project_id, name, number)
);
INSERT INTO service_deployments (project_id, name, id, number, run_id, artifact, status, reason, endpoint, namespace, yaml, created_by, created_at, updated_at)
    SELECT project_id, name, '', 1, run_id, artifact, status, reason, endpoint, namespace, yaml, created_by, created_at, updated_at FROM services;
DROP TABLE services;
-- What a service is: its newest deployment that runs, or else its newest.
CREATE VIEW services AS
SELECT d.project_id, d.name, d.id, d.number, d.run_id, d.artifact, d.status, d.reason, d.endpoint, d.namespace, d.yaml, d.created_by, d.created_at, d.updated_at
FROM service_deployments d
WHERE NOT EXISTS (
    SELECT 1 FROM service_deployments o
    WHERE o.project_id = d.project_id AND o.name = d.name
      AND (o.status = 'running' AND d.status <> 'running'
           OR (o.status = 'running') = (d.status = 'running') AND o.number > d.number)
);
