-- +goose Up
-- One document holds all that people put on an experiment's page: the charts and,
-- from now on, a description.
ALTER TABLE experiment_charts RENAME COLUMN charts_json TO page_json;
UPDATE experiment_charts SET page_json = '{"charts":' || page_json || '}';
