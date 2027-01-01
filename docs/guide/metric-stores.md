# Metrics in a store of their own

Piper keeps metrics in its database, SQLite or PostgreSQL. When they are too many for it, or you
run one of these stores already, they can go there. Everything else stays in the database.

| Metrics in all | Where |
|---|---|
| up to some hundred thousand | SQLite, the default |
| some million | PostgreSQL |
| more, or kept for years | a store of their own |

These are no limits, but what we saw with 2.2 million: SQLite does one thing at a time, so to delete
a run with a million metrics takes it half a minute, and a request in between may wait for about a
second. PostgreSQL takes one or two seconds and no request waits. Piper does not partition its own
tables. Partitions, and how long they are kept, are for the store of their own, where you set them.

```yaml
stats:
  spool:
    dir: ./piper-data/stats-spool   # where metrics wait while the store is down
  metrics:
    url: clickhouse://clickhouse:8123/piper
    username: piper                 # the password in PIPER_STATS_METRICS_PASSWORD
    auto_create: true
```

| Store | `url` | Login | Metrics are in |
|---|---|---|---|
| ClickHouse | `clickhouse://host:8123/piper` | `username`, password | the table `piper_run_metrics` of the database `piper`; `?metrics_table=` for another name |
| Elasticsearch, OpenSearch | `elasticsearch://host:9200/piper` | `username`, password, or `token: ApiKey …` | `piper-metrics` |
| InfluxDB 2 | `influxdb://host:8086/piper?org=acme` | `token` | the bucket `piper`, which you make |

Write `clickhouse+https://` and so on for TLS.

## Who makes the table

With `auto_create: true`, the default, Piper makes a simple structure when there is none, and that
is all it does: a table with a partition for each week in ClickHouse, an index template and an
index for each week (`piper-metrics-2026.12.28`, its Monday) in Elasticsearch and OpenSearch. It
sets no policy and changes nothing later.

With `auto_create: false` Piper makes nothing and only writes and reads under the name above. How
metrics are spread, copied and kept is then yours to choose. This is what Piper needs.

### ClickHouse

```sql
CREATE TABLE piper.piper_run_metrics
(
    id Int64, event_id String,
    project_id String, run_id String, step_name String,
    key String, value Float64, ts DateTime64(9, 'UTC')
)
ENGINE = ReplacingMergeTree
PARTITION BY toMonday(ts)
ORDER BY (project_id, run_id, step_name, id, event_id)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS ttl_only_drop_parts = 1;
```

The columns have to be these. The engine has to be `ReplacingMergeTree` or its replicated kind, as
a batch may arrive twice. The `TTL` and the partition are yours to choose; with these, old weeks are
dropped whole.

A `Distributed` table under this name works as well.

### Elasticsearch and OpenSearch

An index, or an alias with one index to write to, as a rollover needs it:

```json
{
  "aliases": {"piper-metrics": {"is_write_index": true}},
  "mappings": {"properties": {
    "id": {"type": "long"}, "event_id": {"type": "keyword"},
    "project_id": {"type": "keyword"}, "run_id": {"type": "keyword"},
    "step_name": {"type": "keyword"}, "key": {"type": "keyword"},
    "value": {"type": "double"}, "ts": {"type": "date"}
  }}
}
```

```bash
curl -X PUT http://host:9200/piper-metrics-000001 -H 'Content-Type: application/json' -d @index.json
```

The names have to be `keyword`, or no run is found. Put the same mapping in the template of the
indexes that follow. A data stream does not work, as it takes no document twice.

## At the start

The server asks the store before it starts: is the table, index, alias or bucket there, has it the
columns and types above, may this login read and write. If not, or if the store does not answer, the
server says why and does not start. Once it runs, metrics wait in `stats.spool.dir` while the store
is down, and arrive when it is back.

## How long metrics are kept

Set it in the store: a `TTL` in ClickHouse, an ILM policy in Elasticsearch, an ISM policy in
OpenSearch, the retention of the bucket in InfluxDB. A policy that drops a partition or an index
whole costs little; one that deletes metrics one by one costs about as much as writing them.

Piper only writes and reads there, so its login needs no right to delete. When a run or project is
deleted, Piper shows its metrics no more, but they stay in the store until its policy drops them. If
they have to go at once, delete them there by `project_id` and `run_id`.
