-- +goose Up
-- A chart can draw several metrics: y becomes a list.
UPDATE experiment_charts SET charts_json = (
    SELECT json_group_array(json(json_set(value, '$.y', json_array(json_extract(value, '$.y')))))
    FROM json_each(charts_json)
) WHERE json_array_length(charts_json) > 0;
