-- +goose Up
-- export_notebook_executions was stored and shown but never read: notebook
-- execution export is not implemented. Drop the column instead of keeping a
-- setting that does nothing.
ALTER TABLE mlflow_integrations DROP COLUMN export_notebook_executions;

-- +goose Down
ALTER TABLE mlflow_integrations ADD COLUMN export_notebook_executions BOOLEAN NOT NULL DEFAULT FALSE;
