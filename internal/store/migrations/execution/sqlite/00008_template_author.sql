-- +goose Up
-- Who saved a template version, and through which MCP client when an agent did.
ALTER TABLE pipeline_templates ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_templates ADD COLUMN client_id TEXT NOT NULL DEFAULT '';
