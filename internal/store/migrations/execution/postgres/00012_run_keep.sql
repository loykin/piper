-- +goose Up
-- Someone marked the run Keep: retention never deletes it.
ALTER TABLE runs ADD COLUMN keep BOOLEAN NOT NULL DEFAULT FALSE;
