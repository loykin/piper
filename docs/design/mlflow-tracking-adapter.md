# MLflow Tracking Adapter Design

> Status: Partially implemented — Phase 1 (`internal/integration/mlflow`,
> `internal/integration/outbox`). This is the original design; where it and the
> code disagree, the code wins.
>
> | Area | State |
> |---|---|
> | Phase 0, Phase 1: integrations (§5.1), `mlflow` credential kind (§5.2), SSRF policy (§5.3), outbox (§6.3), pipeline run create/params/end export (§7.1, §7.2, §7.4), retry and `Retry-After` (§10.2), integrations REST (§11.1), run links (`/runs/{id}/mlflow-links`) | Implemented |
> | Phase 2: metrics export (§7.3), artifact manifest (§8) | Not implemented; only the outbox backlog fields are shown in the UI |
> | Phase 3: notebook-execution export (§7.5), notebook links (§11.2) | Not implemented. The integration's "export notebook executions" setting was removed because nothing read it |
> | Reconciliation (§10.4), sync jobs (§10.5, §11.3) | Not implemented |
> | §13 config | `max_backlog_events` and `reconcile_interval` not implemented; `poll_interval` exists but is not described here |
> | §16 UI | List, create, edit and detail pages and run-detail links. No sync-jobs UI, notebook links or reconcile action |
> | §17 metrics (`piper_mlflow_*`), §18 `remote_deleted` | Not implemented |
> | Phase 4: registry and serving (§9) | Not implemented |
>
> Written: 2026-08-28
>
> Scope: an optional adapter that safely exports Piper Pipeline runs and
> Piper-managed Notebook executions to an external MLflow Tracking Server, and
> can later be extended to Model Registry integration.
>
> Related docs: [Jupyter Execution + MCP](jupyter-mcp-execution.md),
> [Log/metric storage backend](log-metric-storage-backend.md),
> [Backend playbooks](../playbooks/backend/README.md),
> [Frontend playbooks](../playbooks/frontend/README.md),
> [API conventions](../playbooks/backend/api-conventions.md),
> [Adversarial QA](../playbooks/qa/adversarial-qa.md)

## 1. Summary

Piper already owns this data:

- A Pipeline run's project, pipeline, experiment, parameters, status and times
- Per-step numeric metrics and logs
- Durable artifacts laid out as `{runID}/{step}/{artifact}/...`
- ModelServices that consume artifacts, and their deployment history
- In the future, `NotebookExecution`'s Notebook path, execution status, result and requester

So MLflow need not become Piper's new execution engine or source database.
This design adopts the direction that **Piper is the source of truth and
MLflow is an optional projection**.

```text
Pipeline / Notebook execution
              │
              ▼
      Piper authoritative state
      ├─ run / step repositories
      ├─ statsstore metrics
      ├─ artifact store
      └─ serving / notebook execution history
              │
              ▼
      Durable Integration Outbox
              │
              ▼
        MLflow Adapter Worker
              │
              ▼
      MLflow Tracking Server
      ├─ experiments
      ├─ runs
      ├─ params / metrics / tags
      └─ small Piper artifact manifest
```

Key decisions:

1. Piper run state is the authoritative source. MLflow outages or mismatches
   never change a Piper run's success, failure or cancel status.
2. The integration is a server-side asynchronous export. v1 does not
   automatically inject MLflow credentials into workloads.
3. `internal/event.Bus` is an in-memory notification that drops events for
   slow subscribers, so it is not the trust boundary for synchronization. A
   durable outbox and reconciliation are used instead.
4. Piper IDs and MLflow IDs differ, so there is an explicit mapping table.
   MLflow IDs never impersonate Piper run IDs or get derived by string rules.
5. The v1 artifact mode is `reference`. Piper artifacts are not copied wholesale
   to MLflow; the MLflow run gets a Piper artifact manifest and links.
6. Model Registry is outside v1's automatic sync. Explicit model registration
   and an optional artifact mirror are designed as later phases.
7. Cells a person runs ad hoc in JupyterLab cannot be observed by Piper, so
   they are not tracked automatically. Only `NotebookExecution`s created
   through Piper REST/MCP can be exported automatically.

## 2. Goals and non-goals

### 2.1 Goals

- Allow configuring one or more MLflow Tracking Server connections per project.
- Map Piper Pipeline runs consistently to MLflow experiments/runs.
- Export parameters, metric history, status and pipeline/step metadata asynchronously.
- Optionally export Piper-managed Notebook executions as MLflow runs too.
- Offer an external link to the MLflow run and the sync status in the Piper UI.
- Retry and reconcile after transient MLflow outages, rate limits and timeouts.
- Provide at-least-once export that is safe against duplicate delivery,
  reordering and Piper restarts.
- Keep SQLite/Postgres, the three runtime types and the federated Home/Member
  ownership model.
- Never expose credentials, endpoints or remote error bodies in logs/APIs.

### 2.2 Non-goals

- Using MLflow as Piper's scheduler, queue, runtime or status source.
- Replacing Piper's `statsstore` with MLflow. MLflow is an external tracking
  projection, not a metric query backend.
- Delegating Piper artifact retention to MLflow retention.
- Copying every artifact to the MLflow artifact store in v1.
- Two-way sync between MLflow Model Registry and Piper ModelService in v1.
- Building an MLflow Projects, MLflow Serving or MLflow Pipelines
  compatibility layer in v1.
- Embedding the MLflow UI in Piper as an iframe.
- Syncing run status, params or tags edited in MLflow back to Piper.
- Automatically importing external MLflow runs as Piper runs.

## 3. Mapping the current Piper model to MLflow

### 3.1 Current Piper data

| Piper | Current location | Characteristics |
|---|---|---|
| Project | `internal/project` | Permission and federation routing boundary |
| Experiment | `run.Run.Experiment` | Sweep/group name; may be empty |
| Pipeline run | `internal/pipeline/run.Run` | State source owned by Piper |
| Parameters | `Run.ParamsJSON` | JSON object; values are not limited to strings |
| Step | `run.Step` | String step name, attempts and status |
| Metrics | `statsstore.MetricPoint` | project/run/step/key/value/timestamp |
| Artifacts | `storage.Store` | Durable key `{run}/{step}/{artifact}/...` |
| Model deployment | `serving.Service` | Can link to a Piper run/artifact |
| Notebook execution | Proposed `NotebookExecution` | Only Piper REST/MCP executions are observable |

### 3.2 MLflow mapping

| Piper | MLflow | Notes |
|---|---|---|
| Project + Piper experiment | Experiment | Name template and mapping table |
| Pipeline run | Run | 1:1 mapping |
| Notebook execution | Run | Separate source tag; optional |
| ParamsJSON | Params | Deterministic flatten/string encoding |
| MetricPoint | Metric | Step name included in the key namespace |
| Step status/attempt | Tags | No nested MLflow runs in v1 |
| Piper artifacts | Tags + manifest artifact | v1 reference mode |
| ModelService deploy | Run tags/link | Separate from Registry registration |

No nested MLflow run is created per Pipeline step. A Piper step is an
execution unit with scheduler state and retry attempts; auto-creating MLflow
child runs would multiply runs by the number of steps and complicate the
meaning of retries and the parent lifecycle. v1 makes one MLflow run per
Pipeline run and includes the step name in the metric key/tag namespace.

### 3.3 Why this is not a `statsstore.MetricBackend`

The MLflow integration is not a `internal/statsstore.MetricBackend` implementation.

- `MetricBackend` is the source storage boundary where Piper appends metrics
  and queries them back.
- The MLflow adapter must also handle experiment/run creation,
  parameters/tags, status and the artifact manifest, which is broader than a
  metric storage interface.
- MLflow retention or manual deletion must not break Piper's
  Experiments/Alerting queries.
- Piper metric appends must succeed even if the adapter is slow or failing.

So a one-way structure is used: a durable outbox exports metric snapshots,
already stored successfully in the existing stats backend, to MLflow.

## 4. Authority and consistency rules

### 4.1 What Piper is the source of

- Run/step status and start/end times
- The original JSON of run parameters
- Metric originals and retention
- Artifact keys, storage backend and retention
- The artifact a ModelService actually deployed
- Notebook execution approval, status and results

Deleting or manually editing MLflow data never changes the Piper source.

### 4.2 What exists only in MLflow

- MLflow experiment IDs and run IDs
- MLflow UI links
- User-created tags on the MLflow side
- In the future, MLflow model name/version/alias

The adapter reconciles only the `piper.*` tags Piper owns. Other tags users
created in the MLflow UI are never deleted or overwritten.

### 4.3 Failure isolation

- MLflow API calls are not on the synchronous Pipeline/Notebook lifecycle path.
- MLflow create/log/update failures do not fail the Piper run.
- Endpoint outages show up as outbox backlog and are retried.
- Exceeding the backlog limit does not reject new Piper executions; it marks
  the adapter degraded. An admission limit and operator warnings keep it from
  filling the disk/DB.

## 5. Connection resources and credentials

### 5.1 MLflowIntegration

A connection is a project-scoped DB resource. Adding a connection does not
require editing the server YAML and restarting.

```go
type MLflowIntegration struct {
    ID                     string
    ProjectID              string
    Name                   string
    TrackingURI            string
    CredentialRef          string
    Enabled                bool
    Default                bool
    ExportPipelines        bool
    // No notebook-execution export field: it was removed (migration 00052)
    // because nothing read it. §7.5 would reintroduce one.
    ExperimentTemplate     string
    ArtifactMode           string // reference; future: mirror_selected, mirror_all
    CreatedBy              string
    CreatedAt              time.Time
    UpdatedAt              time.Time
}
```

v1 allows at most one `Default=true` connection per project. Fanning out to
several connections at once greatly increases outbox cardinality and
operational complexity, so it is later scope.

Default experiment template:

```text
piper/{project_id}/{experiment_or_pipeline}
```

- If `Run.Experiment` is set, use it as the last segment.
- Otherwise use the pipeline name.
- Existing run mappings do not change when an external name changes.
- The template result is validated against MLflow's allowed length and characters.
- To avoid collisions, include the stable project ID by default, not the
  project display name.

### 5.2 Credentials

Add `mlflow` to `Credential.Kind`, or use a clear schema on a generic
credential. A dedicated kind is recommended given the UI and connection test.

Supported fields:

| Field | Description |
|---|---|
| `token` | Bearer token; mutually exclusive with username/password |
| `username` | HTTP Basic username |
| `password` | HTTP Basic password |
| `ca_cert` | Optional custom CA; storage/display policy verified separately |

Arbitrary header maps are not supported in v1. Allowing injection of Host,
Content-Length, forwarding headers and so on raises SSRF and credential
confusion risk.

Only the Piper adapter worker reads the credential. It is never passed to
Pipeline containers, Notebook pods, MCP clients or the browser.

### 5.3 Endpoint and SSRF defense

The `TrackingURI` a project admin configures is a target the Piper server
requests, so it is an SSRF boundary. Whether the server may call it is the
installation's outbound policy (`internal/outbound`, the top-level
`outbound:` server config block), the same rule that governs webhook and
Slack alert destinations:

- Only `https`, unless `outbound.allow_http` is set.
- Loopback, private, link-local, unspecified and multicast addresses and
  `localhost` names are refused, both when the integration is created or
  updated (the HTTP handler) and at every connection (every resolved address
  is re-checked at dial time, so DNS rebinding is refused too). A host listed
  in `outbound.trusted_hosts` or an address inside `outbound.trusted_cidrs`
  is exempt: self-hosted MLflow (the deployment form the official docs
  recommend) almost always runs on an internal network/VPC/Kubernetes
  cluster address. The trusted lists only exempt; they never restrict public
  destinations.
- Redirects are never followed.
- Credentials in URL userinfo or query are refused by MLflow's own
  validation, independently of the policy: the tracking URI is stored in
  plain text.
- Limit response body size and duration.
- Log only the canonical host, never the full credential-bearing URL.

The connection test calls experiment search with a limit of 1 and stores only
success/failure and a sanitized message. It does not create experiments or
runs for the test.

## 6. ID mapping and storage model

### 6.1 Experiment mapping

```go
type MLflowExperimentLink struct {
    IntegrationID     string
    ProjectID         string
    PiperGroupKey     string // experiment:<name> or pipeline:<name>
    MLflowExperimentID string
    MLflowName        string
    CreatedAt         time.Time
    UpdatedAt         time.Time
}
```

Unique key:

```text
(integration_id, project_id, piper_group_key)
```

The adapter looks up the mapping first. If absent, it calls MLflow
get-by-name, and creates only if that is also absent. Even if two workers
create at the same time, they must converge through get-by-name after a name
conflict response.

### 6.2 Run mapping

```go
type MLflowRunLink struct {
    IntegrationID     string
    ProjectID         string
    SourceType        string // pipeline | notebook_execution
    SourceID          string // Piper run ID or NotebookExecution ID
    MLflowExperimentID string
    MLflowRunID       string
    MLflowRunURL      string
    SyncStatus        string // pending | syncing | synced | degraded | disabled
    LastSequence      int64
    LastErrorCode     string
    LastErrorMessage  string
    LastSyncedAt      *time.Time
    CreatedAt         time.Time
    UpdatedAt         time.Time
}
```

Unique key:

```text
(integration_id, project_id, source_type, source_id)
```

MLflow run names are made easy for people to identify but are not used as identity.

```text
{pipeline_name}-{short_piper_run_id}
{notebook_name}-{short_execution_id}
```

### 6.3 Durable outbox

```go
type IntegrationOutboxEvent struct {
    ID             string
    IntegrationID  string
    ProjectID      string
    AggregateType  string // pipeline_run | notebook_execution
    AggregateID    string
    Sequence       int64
    EventType      string
    PayloadJSON    []byte
    Status         string // pending | delivering | delivered | dead
    Attempts       int
    NextAttemptAt  time.Time
    LeaseOwner     string
    LeaseExpiresAt *time.Time
    LastErrorCode  string
    LastError      string
    CreatedAt      time.Time
    DeliveredAt    *time.Time
}
```

Unique key:

```text
(integration_id, aggregate_type, aggregate_id, sequence, event_type)
```

The outbox payload holds the bounded snapshot needed for export. Metrics
include key/value/timestamp/step name in the payload so retries still work
after the source backend's retention. Artifact binaries and source code are
never included.

Both SQLite and Postgres must support:

- Ordered claim of pending events
- Re-claim after lease expiry
- delivered/dead handling
- Per-aggregate sequence ordering
- Backlog count and oldest age
- project/integration purge

On SQLite, rather than building complex concurrent workers to imitate
`SKIP LOCKED`, the default dispatcher concurrency is 1. Postgres can raise it
to a bounded concurrency.

## 7. Export lifecycle

### 7.1 Pipeline run start

After Piper `StartRun` creates the run row, it enqueues this snapshot to the outbox:

```text
pipeline_run.created
```

Payload:

- Piper project/run ID
- pipeline name/version
- Piper experiment
- params snapshot
- creator ID
- runtime type
- start/scheduled time
- the public base URL for building the Piper run URL

The adapter worker processes it in this order:

1. Check the integration is still enabled
2. Resolve/create the experiment mapping
3. Look up an existing run link
4. If absent, create the MLflow run
5. Log params and `piper.*` tags
6. Save the link as `synced`

If the MLflow run create response is ambiguous due to a timeout, do not
create again right away. First search the MLflow experiment by
`tags.piper.run_id` and `tags.piper.integration_id` to find and map an
already created run.

### 7.2 Parameters

An MLflow parameter cannot be logged again with a different value for the
same key in a run, so the snapshot is exported exactly once at Piper run
creation.

Encoding rules:

- string/number/bool/null: a stable string form of the JSON scalar
- object/array: canonical JSON string
- No nested flattening by default, because it can collide with user keys.
- Values over the length limit are not silently truncated; a hash and a
  sanitized preview are left as tags and an integration warning is recorded.
- Values are redacted on export: `internal/redact.String` on each value, and a
  value whose key looks like a secret is replaced whole.

Recommended tags:

```text
piper.project_id
piper.run_id
piper.pipeline.name
piper.pipeline.version
piper.experiment
piper.runtime
piper.created_by
piper.source = pipeline
piper.url
piper.integration_id
```

### 7.3 Metrics

Piper metrics carry the step name as a separate field, but MLflow metrics are
distinguished by key within a run. The default key mapping is:

```text
{escaped_step_name}/{escaped_metric_key}
```

- `/`, `%` and control characters are percent-encoded so the mapping is reversible.
- If the final key exceeds MLflow's limit, use a readable prefix + SHA-256
  suffix and leave a mapping tag/manifest.
- Value and millisecond timestamp are preserved.
- An increasing sequence per `(run, step, key)` is used as the MLflow metric `step`.
- Final metrics from `.metrics.json` are exported as the next sequence in the same stream.
- The NaN/Inf policy checks both Piper's collection stage and MLflow's
  constraints and explicitly rejects or encodes. No silent conversion.

Near-real-time path:

```text
stats backend AppendMetrics succeeds
        │
        ├─ metric.recorded in-memory event (for UI/alerting)
        └─ durable MLflow outbox enqueue (for integration)
```

The stats backend and the SQL outbox can be different stores, so a fully
atomic transaction is impossible. Run terminal reconciliation therefore fills
any gaps.

### 7.4 Run end

`pipeline_run.finished` is enqueued only when the Queue's
`endRunLocked` succeeds in the DB's terminal status CAS.

Status mapping:

| Piper | MLflow |
|---|---|
| `running` | `RUNNING` |
| `success` | `FINISHED` |
| `failed` | `FAILED` |
| `canceled` | `KILLED` |

Before handling the end event, the adapter runs metric reconciliation and
artifact manifest creation. On transient errors it retries the event instead
of closing the MLflow run as terminal first. Past the maximum delay, it may
export the data available, close the run as terminal and mark the link
`degraded`.

### 7.5 Notebook execution

Once the execution resource from the
[Jupyter Execution + MCP design](jupyter-mcp-execution.md) is implemented,
export under these conditions:

- The integration opts in to notebook-execution export. No such field exists
  today (it was removed in migration 00052 because nothing read it); building
  this export would reintroduce one
- The execution was approved and entered `queued`
- The target Notebook server and project are within the integration's scope

One Notebook execution maps to one MLflow run.

Tags:

```text
piper.source = notebook_execution
piper.notebook.server
piper.notebook.path
piper.notebook.execution_id
piper.notebook.source_sha256
piper.created_by
piper.mcp.client_id      # only for MCP requests; not a secret
piper.url
```

Notebook source code and full cell output are not put into MLflow
params/tags. The result Notebook and generated files appear only in the v1
artifact reference manifest.

Cells a person runs directly in the JupyterLab UI are not Piper execution
resources, so they are not exported automatically. Tracking them needs a
later "native workload access" feature where the user uses the MLflow SDK
directly in the Notebook.

## 8. Artifact policy

### 8.1 v1: reference mode

The Piper artifact store is the source. Only a small JSON manifest is uploaded to MLflow.

```json
{
  "schema_version": 1,
  "piper_project_id": "project-id",
  "piper_run_id": "run-id",
  "artifacts": [
    {
      "step": "train",
      "name": "model",
      "piper_key": "run-id/train/model",
      "piper_url": "https://piper.example/api/projects/.../artifacts/...",
      "storage_uri": "s3://redacted-or-policy-allowed-uri",
      "size": 12345
    }
  ]
}
```

Manifest path:

```text
piper/artifacts.json
```

Rules:

- Presigned URLs, storage tokens and workload tokens never go in the manifest.
- Storage URIs are included only when project policy allows exposing them.
- The default is the authenticated Piper artifact URL.
- Artifact binaries are not copied to MLflow.
- The UI states that MLflow manifest links can 404 once the Piper artifact TTL passes.
- MLflow artifact retention does not extend Piper retention.

### 8.2 Rationale

Making `mirror_all` the default causes these problems:

- Large models/data are duplicated across two stores
- Piper and MLflow retention differ, so it becomes unclear which is the source
- Cost of downloading remote artifacts to the Piper host and uploading them again
- The storage credentials K8s/Docker workloads hold must be distributed again
- Partial failures and checksum/retry state become a new data pipeline

So v1 focuses on tracking metadata integration.

### 8.3 Later: selected model mirror

For Model Registry registration, a later `mirror_selected` can explicitly
copy only specific artifacts to the MLflow artifact store.

Requirements:

- Only artifacts the user selected
- Store source checksum, size and destination URI in a mapping table
- Multipart/streaming copy and bounded local staging
- Checksum-based idempotency on retry
- No Model Version is created before success
- State that the mirror's lifetime follows MLflow policy even if the Piper
  source artifact is deleted

## 9. Model Registry and Serving

### 9.1 v1 scope

- Only Pipeline/Notebook tracking is exported automatically
- On ModelService deploy, the Piper service name/status/link may be added as
  MLflow run tags
- Registered Models/Model Versions are not created automatically
- MLflow model alias/stage changes do not automatically trigger Piper deploys

Not every `outputs:` artifact is in MLflow Model format, and a Piper
ModelService needs an explicit run command and port. Artifacts cannot be
registered/deployed automatically from their names alone.

### 9.2 Later: explicit registration

Example later API:

```text
POST /api/projects/{project_id}/runs/{run_id}/artifacts/{step}/{artifact}/mlflow-registrations
```

Request:

```json
{
  "integration_id": "...",
  "registered_model_name": "fraud-detector",
  "description": "..."
}
```

This operation checks:

1. The artifact is in MLflow Model layout or a declared supported packaging
2. There is a source URI MLflow can access
3. The selected mirror succeeded, if needed
4. There is a linked MLflow run ID
5. Whether a version with the same source checksum already exists

Piper stores a separate `MLflowModelVersionLink`. Registry versions are never
inferred by string rules.

### 9.3 MLflow → Piper serving

A new variant like the following may later be considered for `ModelService.spec.model`:

```yaml
model:
  from_mlflow:
    integration: production-mlflow
    name: fraud-detector
    alias: champion
```

But a change in the version an alias points to does not trigger an automatic
redeploy. The actual deploy is an explicit Piper action and must pin the
resolved version, source URI and checksum in the service history.

## 10. Delivery, retry and reconciliation

### 10.1 Delivery semantics

MLflow REST has no general idempotency key that accepts a Piper outbox event
ID, so the adapter is at-least-once delivery.

- experiment/run create: converge duplicates through `piper.*` tag search
- tag update: the same key/value set is treated as idempotent
- run status update: check the current remote state, then apply
- parameter: on ambiguous failure, GET the remote run and check whether the same value exists
- metric: resend with stable key/timestamp/step/value; duplicate identical
  points are treated as the same observation
- artifact manifest: overwrite a fixed path with the same content hash

### 10.2 Retry

Retried:

- network timeout/reset
- HTTP 408/425/429
- HTTP 5xx
- transient MLflow resource pending states

Not retried:

- auth/permission 401/403
- invalid endpoint/API schema
- missing credential
- validation/length errors

Retries use exponential backoff + jitter and honor `Retry-After` when present.
An event that is not retried becomes a dead event, and its run link, if any,
`degraded` with the error. There is no health verdict on the integration: its
backlog (pending, dead, oldest pending) and the connection test say how it is
doing.

### 10.3 Ordering

Order is guaranteed per aggregate.

```text
created -> metrics/artifact snapshot -> finished
```

Different Piper runs can be processed in parallel. An `(aggregate_id,
sequence)` gate keeps a run's `finished` from being processed before earlier
metrics.

### 10.4 Reconciliation

The reconciler periodically compares:

- Piper terminal runs of enabled integrations that have no link
- Metrics newer than `LastSequence`
- Runs that are terminal in Piper but RUNNING in MLflow
- Links whose create is ambiguous because they have no MLflow run ID
- Stale pending/delivering leases
- Artifact manifest hash mismatches

The metric store can be an external backend, so it is queried with cursor
pagination and the outbox is refilled in bounded batches. A whole project's
metrics are never loaded into memory at once.

Reconciliation does not pull remote MLflow changes into Piper. It only
realigns the projection Piper owns.

### 10.5 Dead letter and manual resync

Events that do not recover automatically, such as validation errors, move to
`dead`. Only a sanitized code/message is kept, never raw credentials or the
full remote body.

A project admin can create a sync job per run or per integration.

```text
POST /api/projects/{project_id}/mlflow-sync-jobs
```

This API returns an asynchronous `MLflowSyncJob` resource with `201`. A full
resync is never performed inside the HTTP handler.

## 11. REST API

### 11.1 Integrations

| Method | Path | Minimum role | Description |
|---|---|---:|---|
| `GET` | `/mlflow-integrations` | viewer | Connection list without credentials |
| `POST` | `/mlflow-integrations` | admin | Create a connection, `201` |
| `GET` | `/mlflow-integrations/{id}` | viewer | Connection/backlog |
| `PUT` | `/mlflow-integrations/{id}` | admin | Replace connection settings |
| `DELETE` | `/mlflow-integrations/{id}` | admin | Disable/delete the connection, `204` |
| `POST` | `/mlflow-integrations/{id}/test` | admin | Sanitized connection test result |

Default delete behavior:

- Stop the dispatcher
- Keep pending outbox events in a `disabled` state
- Keep Piper→MLflow mappings
- Do not delete MLflow experiments/runs
- Do not delete the credential, which is a separate resource

A full purge is a separate admin operation requiring explicit confirmation.

### 11.2 Run links

| Method | Path | Minimum role | Description |
|---|---|---:|---|
| `GET` | `/runs/{id}/mlflow-links` | viewer | Sync status and safe MLflow UI URL |
| `GET` | `/notebook-executions/{id}/mlflow-links` | viewer | Notebook execution link |

MLflow API credentials and raw artifact URIs are never returned.

### 11.3 Sync jobs

| Method | Path | Minimum role | Description |
|---|---|---:|---|
| `POST` | `/mlflow-sync-jobs` | admin | Create an integration/run-scoped reconcile job |
| `GET` | `/mlflow-sync-jobs?limit=&offset=` | admin | History with `X-Total-Count` |
| `GET` | `/mlflow-sync-jobs/{id}` | admin | Progress and sanitized errors |
| `POST` | `/mlflow-sync-jobs/{id}/cancel` | admin | `204` |

New endpoints are added to `docs/reference/openapi.yaml` in the same change. JSON fields
and queries are `snake_case`; errors follow the API conventions.

## 12. Backend package boundary

Proposed structure:

```text
internal/integration/
  outbox/
    model.go
    repository.go
    dispatcher.go
  mlflow/
    model.go
    repository.go
    service.go
    client.go
    exporter.go
    reconcile.go
    handler.go
    public.go

internal/store/sqlite/
  mlflow.go
  integration_outbox.go

internal/store/postgres/
  mlflow.go
  integration_outbox.go
```

Dependency direction:

```text
run / metric / notebook lifecycle
              │ snapshot enqueue
              ▼
      integration/outbox
              │
              ▼
      mlflow.Exporter
       ├─ MLflowClient
       ├─ run/metric/artifact readers
       └─ mapping repositories
```

`MLflowClient` wraps only the minimal subset of the official Tracking REST API that is needed.

```go
type Client interface {
    GetExperimentByName(context.Context, string) (*Experiment, error)
    CreateExperiment(context.Context, CreateExperimentRequest) (*Experiment, error)
    CreateRun(context.Context, CreateRunRequest) (*Run, error)
    GetRun(context.Context, string) (*Run, error)
    SearchRuns(context.Context, SearchRunsRequest) (RunPage, error)
    LogBatch(context.Context, LogBatchRequest) error
    UpdateRun(context.Context, UpdateRunRequest) error
    UploadArtifact(context.Context, string, string, io.Reader, int64) error
}
```

Do not call the MLflow SDK as a subprocess or add a Python sidecar. The HTTP
client is implemented in Go to keep Piper a single Go binary.

Official API references:
[MLflow REST API](https://mlflow.org/docs/latest/api_reference/rest-api.html),
[Tracking Server](https://mlflow.org/docs/latest/self-hosting/architecture/tracking-server/),
[Artifact Stores](https://mlflow.org/docs/latest/self-hosting/architecture/artifact-store/),
[Model Registry](https://mlflow.org/docs/latest/ml/model-registry/workflow/).

## 13. Configuration

Per-project connection values are stored in DB resources. Server config holds
only the dispatcher's operational limits; which tracking URIs the server may
call is the top-level `outbound:` block (§5.3).

```yaml
integrations:
  mlflow:
    enabled: true
    dispatcher_concurrency: 2
    batch_size: 100
    request_timeout: 10s
    max_attempts_before_dead: 20
    max_backlog_events: 100000
    reconcile_interval: 10m
    lease_duration: 30s

outbound:
  allow_http: false
  trusted_hosts:
    - "mlflow.internal"
  trusted_cidrs: []
```

- With `enabled=false`, project integration CRUD still works but the
  dispatcher does not run, and the UI shows a system-disabled state.
- `request_timeout` is unrelated to the Pipeline run timeout.
- `batch_size` must be at most the MLflow Log Batch limit.
- Config validation rejects negative durations, excessive batches, empty
  `outbound.trusted_hosts` entries and invalid `outbound.trusted_cidrs`.

## 14. Federation

The MLflow adapter runs on the Member that actually owns the Project and run.

- Home never exports to MLflow directly.
- MLflowIntegration, credentials, mappings and the outbox are Member-owned project data.
- The Home UI/API relays to the Member through ordinary project routing.
- Home receiving Member events and exporting them again would create
  duplicate runs, so it is forbidden.
- Each Member may use a different MLflow endpoint.
- When a Member is offline, Home only shows a stale sync status and never exports in its place.
- Moving/transferring a Project does not automatically move or copy MLflow
  runs. A separate migration preserving existing links and provenance is needed.

Federated tests must confirm that a remote project does not fall through to
Home's local mapping/outbox repository.

## 15. Security and privacy

### 15.1 Secret redaction

The following are never exported to MLflow:

- Credential values and the resolved environment
- The full Pipeline YAML
- Notebook source code
- Jupyter/MCP/storage/workload tokens
- Secrets contained in raw command lines
- Full error stacks or remote response bodies

Even when a parameter is not declared as a secret, Piper's existing redaction
rules apply first. Even after redaction, when a project admin enables an
integration, the data boundary — "run parameters and metrics are sent to an
external MLflow" — is shown clearly.

### 15.2 Remote response

- Maximum response body size limit
- On JSON decode errors, the beginning of the body is never logged verbatim
- Only the MLflow error code and a sanitized message are kept
- HTML proxy/error pages may reflect credentials, so they are not stored

### 15.3 TLS and network

- HTTPS verification is mandatory in production
- No `insecure_skip_verify` option is offered
- Custom CAs are read from the credential/secret store
- A network policy allowing tracking server access only from the Piper server is recommended
- MLflow UI links are for the browser and never carry API credentials in the query

## 16. UI

### 16.1 Integrations list

Add an Integrations route to the project, using `DataBodyTemplate.Resource` + DataGrid.

Columns:

- name
- tracking host
- enabled/default
- pipeline/notebook export scope
- pending/dead event counts
- oldest pending age
- last successful sync

Create uses a dedicated route, row click a SidePanel, and delete an AlertDialog.

### 16.2 Create/edit form

Use `DataBodyTemplate.Group layout="stacked"`, React Hook Form and Zod.

- name
- tracking URI
- credential reference
- experiment template
- pipeline export toggle
- Notebook execution export toggle
- artifact mode (only `reference` enabled; future values disabled with an explanation)
- enabled/default
- connection test

Credential values are never refilled into the form.

### 16.3 Run/Notebook detail

Add a small External Tracking section to the existing detail panels.

- sync status
- Abbreviated MLflow experiment/run IDs
- "Open in MLflow" external link
- last synced time
- degraded error code and a reconcile action for admins

Without an MLflow link, the existing metrics/artifacts UI on the Piper run detail works as before.

### 16.4 Sync jobs

Resync history uses server-side pagination and a detail SidePanel. A
large reconcile is never left hanging on a browser request after a button click.

## 17. Observability

Recommended metrics:

- `piper_mlflow_exports_total{event_type,status}`
- `piper_mlflow_export_duration_seconds{operation}`
- `piper_mlflow_outbox_pending`
- `piper_mlflow_outbox_oldest_seconds`
- `piper_mlflow_outbox_dead`
- `piper_mlflow_reconcile_total{status}`
- `piper_mlflow_remote_requests_total{operation,status_class}`

Project IDs, run IDs and MLflow run IDs are not Prometheus labels. Their
cardinality is high, so they are used only as structured log fields.

Structured log fields:

- `integration_id`
- `project_id`
- `piper_run_id` or `notebook_execution_id`
- `mlflow_experiment_id`
- `mlflow_run_id`
- `outbox_event_id`
- `operation`
- `attempt`
- `error_code`

Tokens, passwords, the full TrackingURI, params payloads and full artifact
manifests are never logged.

## 18. Retention and deletion

- MLflow runs are not deleted automatically when a Piper run's TTL passes.
- Piper artifact TTL does not extend MLflow metadata lifetime.
- Deleting an integration does not delete remote MLflow data.
- Project purge requires an explicit choice about remote deletion before the
  local mappings/outbox are deleted.
- Remote delete is a separate destructive job requiring a dry run, a target
  count and confirmation.
- If a user deletes a run in MLflow, the reconciler does not restore it by
  default and marks the link `remote_deleted`. An admin must explicitly recreate it.

These rules keep the adapter from silently undoing deletions users made on
purpose in an external system.

## 19. Implementation phases

### Phase 0 — Contract and prerequisite fixes

- Resolve the metric collection path and the known git-source `.metrics.json` QA finding
- Settle the parameter redaction/export policy
- Confirm project admins' external data export permission
- Decide the TrackingURI allowlist/SSRF policy
- Decide the minimum supported MLflow version and the REST API compatibility test matrix

### Phase 1 — Connections and Pipeline tracking

- `mlflow` credential kind and connection test
- MLflowIntegration CRUD/UI
- experiment/run link repositories and SQLite/Postgres migrations
- Durable outbox and dispatcher
- Pipeline create/params/final status export
- MLflow link on run detail

### Phase 2 — Metrics and artifact reference

- Metric outbox enqueue and key/step mapping
- Terminal reconciliation
- Piper artifact manifest creation/upload
- Backlog/dead-letter UI and sync jobs
- Verification with external stats backends

### Phase 3 — Notebook execution tracking

- Wire lifecycle events after the Jupyter Execution design is implemented
- NotebookExecution→MLflow run mapping
- Safe tags from MCP client metadata
- Result Notebook/artifact reference manifest

### Phase 4 — Registry and native SDK access

- Selected model mirror
- Explicit Registered Model/Model Version creation
- Review a `from_mlflow` artifact resolver
- A separate credential policy giving workloads/Notebooks MLflow SDK access
- MLflow alias→Piper explicit deploy workflow

Each phase ships independently behind a feature flag, and no earlier phase's
Piper source behavior is tied to MLflow availability.

## 20. Testing and adversarial QA

### 20.1 Unit tests

- Experiment template and name escaping
- Parameter canonical encoding/redaction/length
- Metric key escaping, collision hash and sequence
- Piper→MLflow status mapping
- Convergence through tag search after an ambiguous run create timeout
- Remote verification on ambiguous param retry
- Outbox unique/claim/lease/order/backoff/dead-letter
- Handling of pending events while an integration is disabled/deleted
- SSRF: userinfo, redirect, DNS rebinding, private/link-local addresses
- Error response redaction
- No credentials in public DTOs

### 20.2 Repository conformance

Verified identically on SQLite and Postgres:

- Integration CRUD/default uniqueness
- Experiment/run link uniqueness
- Aggregate sequence ordering
- Worker lease expiry and reclaim
- Pagination/count
- Project purge
- Concurrent claim

### 20.3 MLflow integration tests

Verified against a real database-backed MLflow Tracking Server:

- Experiment get/create conflict
- Run create/search/get/update
- log-batch limits and validation errors
- Repeated metric points
- Artifact manifest upload/read
- Auth failure and credential rotation
- Rate limit/5xx/timeout proxy
- Recovery after backlog while MLflow restarts
- The MLflow UI URL points at the actual run

The Model Registry phase is verified separately on a real server, where a
database-backed backend is required.

### 20.4 Piper runtime QA

Per `docs/playbooks/qa/adversarial-qa.md`, configure `baremetal`, `docker` and
`k8s` each as a separate Piper instance.

On each runtime, through the real UI forms:

1. Create an MLflow credential and integration, and run the connection test
2. Submit a Pipeline
3. Produce streaming metrics and `.metrics.json` final metrics
4. Produce output artifacts
5. Run a success, a failure and a cancel run
6. Cross-check the Piper UI, DB/outbox, Piper logs and the MLflow UI/API
7. Run with MLflow stopped, restart it, and confirm the backlog drains
8. Check lease/reconciliation across a Piper restart
9. Check the expected stale-link state of the MLflow manifest after the artifact TTL

In the Notebook phase, also confirm that cells run directly in the Jupyter UI
are not exported automatically, and only REST/MCP `NotebookExecution`s are.

### 20.5 Federation QA

- Create an integration for a Member-owned project from the Home UI
- A run is exported to MLflow exactly once, from the Member
- No duplicate mappings/outbox entries after Home/Member reconnect
- Different MLflow endpoints per Member
- A remote project does not fall through to Home's local repositories
- Home never sees or stores MLflow credentials

### 20.6 Exit criteria

- Piper Pipeline/Notebook status converges normally even with MLflow fully down.
- Only one MLflow run is created per Piper run.
- Params, metric history, terminal status and links match.
- Artifact binaries are not copied unintentionally.
- Credentials and secret parameters are not exposed in MLflow/APIs/logs.
- Outbox redelivery and reconciliation reliably converge gaps/duplicates.
- SQLite/Postgres, the three runtimes and the Home→Member path are actually verified.

## 21. Open decisions

Settle before implementation:

1. Whether the default experiment mapping is `project/experiment-or-pipeline`,
   or one experiment per project + tags
2. Whether project admins can register external endpoints directly, or may
   only choose from a host allowlist / need system admin approval
3. The parameter export allowlist/denylist and secret classification policy
4. The minimum supported MLflow version and self-hosted/vendor compatibility scope
5. The recreate policy for remote-deleted MLflow runs
6. How MLflow users can authenticate to open Piper artifact URLs
7. Whether Notebook execution export defaults to off
8. Whether the Model Registry phase requires `mirror_selected`, or allows
   direct references to external S3 URIs

Default recommendations:

- Experiment is `piper/{project_id}/{experiment_or_pipeline}`
- Project admins choose endpoints within the system allowlist
- Parameters are exported by default, with existing redaction + a project denylist
- Artifacts are reference only
- Notebook execution export is off by default
- Remote deletes are never restored automatically
- Model Registry registers only artifacts whose selected mirror succeeded
