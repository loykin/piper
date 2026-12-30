# Consistent run metric comparisons

> Status: Implemented

## Problem

The run list ranked by the maximum of the local `run_metrics` table, while
the UI showed the last sample of the first history page. A run that scored 99
and then 10 outranked one that ended at 75. After 1,000 samples the shown
value was not the last. With an external metrics backend the ranking read a
table that had no rows.

## Rationale

- The last value, as MLflow shows for a run, because it is what the run ended
  with. Selecting a minimum or maximum can be added at the same reduction.
- Record ID order, not time: timestamps can tie or arrive late.
- One reduction over `QueryMetrics` instead of one query per backend. Reading
  a history costs one request per 1,000 samples; on SQLite 10,000 samples take
  about 20 ms and 100,000 about 0.4 s. If longer histories become common, the
  reduction moves into the backends behind the same function.
- A larger first page was rejected: it only moves the limit.

## Where the rules are

[logs-metrics](../architecture/components.md#logs-metrics),
[pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle),
[ui](../architecture/components.md#ui) and the
[REST reference](../reference/openapi.yaml).
