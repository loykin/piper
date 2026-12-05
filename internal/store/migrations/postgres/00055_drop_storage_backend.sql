-- +goose Up
-- Drops the storage-change stamps (docs/design/project-isolation.md §4, R3).
-- Changing storage.url means the old objects are gone and reads answer 404;
-- nothing records which backend a row was written under.
ALTER TABLE runs DROP COLUMN storage_backend;
ALTER TABLE pipeline_templates DROP COLUMN storage_backend;

-- +goose Down
ALTER TABLE runs ADD COLUMN storage_backend TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_templates ADD COLUMN storage_backend TEXT NOT NULL DEFAULT '';
