-- +goose Up
-- Viewers belong to their project and go with it
-- (docs/design/project-isolation.md §4, A10): project delete stops the
-- project's viewers, and the project row's delete removes their rows
-- through this foreign key.
ALTER TABLE viewers ALTER COLUMN project_id DROP DEFAULT;
ALTER TABLE viewers ADD CONSTRAINT viewers_project_id_fkey FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE viewers DROP CONSTRAINT viewers_project_id_fkey;
ALTER TABLE viewers ALTER COLUMN project_id SET DEFAULT '';
