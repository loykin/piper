-- +goose Up
-- Whether agents may read the contents of run artifacts over MCP. A project that
-- set only this has an empty mcp_policy: the installation's default.
ALTER TABLE notebook_execution_policy ADD COLUMN artifact_contents BOOLEAN NOT NULL DEFAULT TRUE;
