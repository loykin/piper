-- +goose Up
-- An upload is a named, write-once folder of files in a project
-- (docs/design/project-isolation.md §2.1). Its files live under
-- projects/<p>/uploads/<id>/; the row is written after them and is the only
-- "this upload exists" fact.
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

-- +goose Down
DROP TABLE uploads;
