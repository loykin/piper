-- +goose Up
-- The keys of a Member's own stores are in its config; the reserved project that
-- held them is gone.
DELETE FROM projects WHERE id = 'system';
