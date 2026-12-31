-- +goose Up
-- A chart can draw several metrics: y becomes a list.
UPDATE experiment_charts SET charts_json = (
    SELECT jsonb_agg(jsonb_set(chart, '{y}', jsonb_build_array(chart->'y')) ORDER BY place)::text
    FROM jsonb_array_elements(charts_json::jsonb) WITH ORDINALITY AS charts(chart, place)
) WHERE jsonb_array_length(charts_json::jsonb) > 0;
