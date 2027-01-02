# Components, Owners and Contracts

> Read this when: designing a feature, adding state, wiring two parts
> together, or writing an implementer brief.
> Parent: [architecture/README.md](README.md)

This is the **Today** map, taken from the code. Target structure and known
gaps are in the [overview](overview.md) (P1–P6, A1–A7, R2–R8); this page does
not restate them. Each `##`/`###` heading below is a node of the
[documentation tree](README.md#documentation-tree): it names its code, the
state it alone writes, and the playbooks (leaves) and ADRs attached to it.
Rules live in the leaves; a leaf refines its node and never contradicts it
([docs/README.md](../README.md) rule 1).

Field key: **Does** responsibility · **Owns** state it alone writes ·
**Interfaces** what it exposes / calls · **Must not** what belongs to another
owner · **Code** · **Leaves** · **ADRs**.

## Components

### api
HTTP API and server composition: one composition root per plane and the
bundling root ([ADR 0010](../decisions/0010-separate-control-and-execution-planes.md),
[design/control-execution-split.md](../design/control-execution-split.md)).
- **Does**: builds each plane from its own part of the config, registers
  its routes and middleware (auth, project role, workload token), starts
  background loops, wires components together through callbacks.
  `internal/controlplane` is the control plane's root (auth and users, the
  project directory and membership, the federation directory and tunnel
  server wiring, the UI, `/api`, the project relay, the MCP edge).
  `internal/execplane` is the execution plane's root (runtime, queue,
  managers, access, the execution store, the Member project and system
  routers, the workload listener, `CreateProject` / `DeleteProject`, and
  the unexported Member behind the endpoint). `internal/app` bundles them:
  a Home builds the control plane and, when `runtime.type` is set, an
  execution plane that it reaches only through the in-process transport
  (the Local Member); a Member (`app.NewMember`) builds only the execution
  plane. A Home without `runtime.type` has no Local Member and starts with
  an empty directory.
- **Owns**: `data_dir/.server-secrets.yaml` (`cmd/piper/config/server_secrets.go`,
  only the running planes' keys);
  uploads, the folders `projects/<p>/uploads/<name>/…` (no table), built only by
  `internal/objectkey` (`internal/execplane/uploads.go`, `internal/upload`);
  the default project of a Home with a Local Member
  (`controlplane.App.EnsureDefaultProject`: the Local Member's row over the
  in-process transport, then the directory entry).
- **Interfaces**: two listeners. The control listener (`server.http_addr`,
  `controlplane.App.Handler`): REST under `/api` ([contract-rest](#contract-rest)), the
  UI, `/health` and `/metrics` (process registry). Its router registers only
  control-plane routes and the Member-scoped system relay
  (`/api/system/federation/members/{m}/…`, system admins only, relayed to
  Member `m`'s `/system/…` router with a system delegation). The MCP
  endpoint has its own route, `ANY /api/projects/{p}/mcp`, its only public
  path: it checks the MCP Origin/Host policy and answers CORS for an allowed
  origin (`checkMCPEdge`, before any credential is read), authenticates an
  agent token or the session credential (`authenticateMCP`), authorizes the
  project and then runs the same relay step. Every other
  `/api/projects/{p}/…` and `/projects/{p}/…` path, the project event
  stream included, is relayed to the owning Member by the NoRoute handler,
  which reads only the session credential ([federation](#federation)).
  The workload listener (`runtime.workload_addr`, `execplane.App.WorkloadHandler`,
  served by `ServeWorkload`): only `/store` ([contract-store](#contract-store);
  docker and k8s), `/metrics` (with the run/queue collector) and `/health`.
  A Home with a Local Member runs both (`app.App.Serve`); a Member runs
  only the workload listener. `/metrics` takes only `server.metrics_token`
  on both. The root package `piper` delegates to `*app.App`.
- **Must not**: hold domain rules; it composes, the domain packages decide.
  `internal/controlplane` imports no execution-plane package and
  `internal/execplane` no control-plane package
  (`scripts/check-plane-imports.sh`, [package-layout](../playbooks/backend/package-layout.md#plane-import-rule)).
- **Code**: `internal/controlplane`, `internal/execplane`, `internal/app`,
  `internal/httpx`, root package, `cmd/piper`.
- **Leaves**: [package-layout](../playbooks/backend/package-layout.md).

### projects-auth
Projects, members, users, sessions and credentials.
- **Does**: project CRUD and membership roles; accounts, sign-up, login and sessions; agent
  tokens; encrypted credentials of a project resolved into step env.
- **Owns**: on the control plane, `project_directory` (name, description,
  `owner_member_id`), `project_members` (FK to `project_directory`),
  `users`, `auth_sessions` (each login or refresh adds a row and deletes
  the expired ones; a refresh ends the old session within 10 s through its
  `expires_at`, `auth.RotationOverlap`, and `revoked_at` means logout or
  revoke-all), `login_history`, `agent_tokens` (FK
  `(project_id, user_id)` to `project_members`, cascade; stored as a
  SHA-256 hash; the built-in provider is the only writer); on the execution plane,
  `credentials`, `credential_values`. The execution `projects` row (`id`,
  `created_at`) belongs to the owning Member ([federation](#federation)).
- **Interfaces**: `project.Require(…, role)` middleware; `security.Identity`
  in the request context; `credential.Store.ResolvePipelineEnv`.
  **Accounts.** `auth.Provider` is the only writer of `users`, and every change of
  an existing account goes through its `change`, which reads, checks and writes under
  one lock. An account is made by an admin (Users page, `piper user create`), by
  the first-run setup while there is none at all, or by a person who signs up
  (`POST /api/auth/signup`, unless `server.disable_sign_up`). One that signed up is
  `pending` until a system admin approves it; at most 100 wait at a time
  (`auth.MaxPendingAccounts`). A pending or disabled account authenticates nowhere,
  agent tokens included; which of the two it is, is said only after the right password.
  A password an admin chose sets `must_change_password`: until the user has changed it,
  the control plane's `authenticateUser` answers 403 `password_change_required` outside
  `/api/auth/`. Agent tokens are credentials of their own and keep working through
  a password change; disabling the account stops them. A change or a reset ends the
  user's sessions; an access token that is already out ends with its 15 minutes.
  The last system admin who can sign in cannot be deleted, demoted or disabled
  (`security.ErrLastAdmin`, 409): with no account left the first-run setup would open
  to anybody. `piper user reset-password` is the way back in when no admin can sign in.
  Repeated sign-ins, sign-ups and password changes wait (`auth.attemptLimiter`, in
  memory): five are free, then 1 s, doubling up to 1 min, per account and address of the
  connection, 429 with `Retry-After`. It never locks an account. Forwarded headers are
  not read, so behind a reverse proxy everybody has the proxy's address.
  An agent token (`piper_agent_…`) is a long-lived credential a member
  creates for themselves in one project, with a role at most their own and
  an expiry of 1–365 days. `security.AgentAuthenticator` turns it into an
  identity of its holder (never a system admin) with
  `Identity.ProjectScope` (project and role ceiling); the Authorizer
  (`auth.Provider.ProjectRole`) is the only place the scope applies:
  another project → 403, otherwise min(current membership, ceiling).
  `security.AgentTokenManager` serves `…/agent-tokens`
  ([contract-rest](#contract-rest)); a token name is unique per holder and
  project (the repository maps the unique-key violation to
  `security.ErrAgentTokenNameTaken`, 409), at most 128 characters, with no
  control or text-direction characters. Removing a membership deletes its
  tokens (cascade), so the next call with one answers 401. Agent tokens authenticate only the MCP
  route ([api](#api),
  [ADR 0011](../decisions/0011-agent-tokens-authenticate-only-mcp.md)).
  `security.ProjectRole` owns the role names (`String`,
  `ParseProjectRole`); `security.RequireSystemAdmin` is the one
  system-admin guard. `GET /api/projects` (directory order, filtered to the
  caller's memberships unless system admin) and `GET /api/projects/{p}`
  carry the caller's `role` (the one the server enforces) and
  `membership_role` (their own membership, null when not a member; it
  differs from `role` for a system admin and bounds what they hold in their
  own name, an agent token). Each project operation's minimum role is
  declared in the REST contract (`x-piper-role`,
  [api-conventions](../playbooks/backend/api-conventions.md#project-roles)).
  `project.Require` reads the directory. Project create calls a
  `BeforeCreate` hook, which sends `memberclient.Client.CreateProject` to
  the owner before the directory entry is written (an unreachable owner
  answers 503 and nothing is written). Project delete calls a `BeforeDelete` hook, which sends
  `memberclient.Client.DeleteProject` to the project's owning Member
  ([retention-deletion](#retention-deletion)); the handler then deletes the
  Home's directory row.
- **Must not**: delete project-owned resources itself; that is the hook's job.
- **Code**: `internal/project`, `internal/auth`, `internal/security`, `internal/credential`, `internal/redact`.
- **Leaves**: none of its own; see [contract-rest](#contract-rest),
  [notebooks#access](../playbooks/backend/notebooks.md#access) and, for
  where Piper's credentials must not go,
  [contract-workload-proxy](#contract-workload-proxy).

### pipelines
Pipeline runs from submission to terminal status. Sub-nodes below.
- **Leaves**: [pipelines](../playbooks/backend/pipelines.md).

#### pipelines-lifecycle
- **Does**: creates runs (API, template, schedule, template sweep, rerun),
  continues interrupted runs and, on a retry, failed ones
  ([Retry and Rerun](../playbooks/backend/pipelines.md#retry-and-rerun)), triggers `on_success.deploy`. Deleting runs is
  [retention-deletion](#retention-deletion)'s.
- **Owns**: `runs` rows (create) including `template_version_id`,
  `pipeline_version` (the version's number) and `data_interval_end`, all fixed
  at start; `name`, a person's label that need not be unique, and `keep`, which holds the run back from
  retention, are no workload input and can change at any time (`PATCH /runs/{id}`); initial `steps` rows (`pending`); the way back on a retry, `runs.status`
  `failed` → `running` and its unfinished steps → `pending`
  (`ReopenFailed`, one transaction); local run workspaces
  under `OutputDir/work/projects/<p>/runs/<pipeline>/<run>/` (`objectkey`), deleted
  with the run's files. Derives each task's `source_snapshot` from the
  run's template version (start, rerun, retry, recovery).
- **Reads** the run's saved definition and overrides to derive
  [experiment step inputs](../playbooks/backend/pipelines.md#stored-pipelines-and-templates)
  in the run response. This adds no stored state.
- **Reads** metric values only through `statsstore.LatestMetrics`
  ([logs-metrics](#logs-metrics)): `GET /runs/{id}/metrics/latest`, and the
  metric order of `GET /runs`, ranked before paging with missing values last.
  The run repositories do not read metrics.
- **Interfaces**: `runlifecycle.Manager.StartRun*`, `StartSweep` (template
  version only); every HTTP operation that starts
  one run answers `201 RunCreated {run_id}`, a retry `200 RunStatus`;
  calls `Queue.Add` / `Recover` with a `queue.RunInput`. `StartRun` first
  applies the runtime's pipeline gate (`Deps.ValidatePipeline`, the
  composed backend's `pipeline.RuntimeValidator`; a rejection is invalid
  run input, 400).
- **Must not**: end a run itself; it asks the queue (`Queue.FailRun`,
  `Queue.Cancel`).
- **Code**: `internal/runlifecycle`, `internal/pipeline` (parse, DAG), `internal/pipeline/run`.

#### pipelines-requests
- **Does**: takes the runs an MCP client asks for (`piper_start_runs`), starts
  them at once or holds them for a project admin, as the project's execution
  policy says ([notebooks](#notebooks)), and continues a start that a stopped
  server left (`Recover`).
- **Owns**: `run_requests` rows and their status. Every move names the status it
  leaves (`Repository.Move`), so a request is decided once.
- **Interfaces**: `Service.Create` (MCP only), `Approve`, `Deny`, `Cancel`; REST
  `/run-requests` reviews them, no route creates one. Starts through
  `runlifecycle.StartSweep`, with the request's id as the operation id and the
  requester as the runs' creator.
- **Must not**: follow or change the runs it started.
- **Code**: `internal/runrequest`; the tools are `internal/pipeline/run/mcptools`.

#### pipelines-experiment-charts
- **Does**: keeps what people put on the page of an experiment, for everybody in
  the project: a description and the charts they arranged, as one JSON document
  ([experiment-page](../design/experiment-page.md)).
- **Owns**: `experiment_charts` rows. An experiment is no row, only a tag of runs, so
  its page is kept by name, outlives its runs and goes with the project. No row, or a
  page without charts, means the default charts.
- **Interfaces**: `GET` and `PUT /experiment-charts/{experiment}`, and the
  MCP tools `piper_get_experiment_charts` and `piper_save_experiment_charts`, both
  over `experimentchart.Service`; to change them takes the member role. A save names the revision it was made from and
  answers 409 when that is no longer the stored one.
- **Must not**: read runs, metrics or files. A chart names its metrics, or a file and
  its columns, and the page draws what the runs have.
- **Code**: `internal/experimentchart`.

#### pipelines-queue
- **Does**: in-memory DAG scheduling, retries, dispatch, completion validation,
  run finalization.
- **Owns**: `steps.status`/attempts after creation; the terminal `runs.status`
  through `FinalizeStatusCAS`. How: [execution model](execution-model.md#state-ownership--the-server-is-authoritative).
- **How a run ends**: `Queue.endRunLocked` is the only writer of a terminal
  status and emits what hangs on it, once and only when the write applied:
  the `run.completed`/`run.canceled` event, `OnRunOutcome` (pipeline
  notifications, MLflow finish, `OnRunEnd`) and, after a success,
  `OnRunSuccess` (`on_success.deploy`). A retried run ends again, with all of
  that again. A run the queue never got ends through `Queue.FailRun` (it could
  not start or continue), which also puts the cause on its unfinished steps. `scripts/check-run-end.sh` (`make lint`)
  fails on a second writer.
- **Step time limit** (`options.timeout`): the user sets it, the queue turns
  it into the attempt's deadline, and the runtime alone enforces it, because
  only the runtime can stop the command: `directruntime.Runtime` on baremetal
  and docker, Kubernetes (`activeDeadlineSeconds`) on k8s. It stops the
  command, then reports the attempt as failed. The queue has no timer of its
  own: it records that result and decides on a retry, like for any failure.
- **Is a running step still there**: the runtime alone decides, because only
  it can look. When the queue takes over a run with a running step (after a
  restart, or in the reconcile pass), it hands the step to the runtime with
  `ExecutionBackend.Resume`, and the step is running like any other. The
  runtime looks for that one workload by its runtime key: still running, it
  follows it; ended, it reports the workload's own result; gone, it reports a
  failed result at once; unable to look, it keeps looking and the step stays
  running. The queue never infers a loss from silence: no lease, grace
  period or maximum age.
- **Cancelling a step**: the queue decides that a run is canceled, and the
  runtime alone stops its steps. The queue hands a step over
  (`Dispatch`, `Resume`) and marks it running under one lock, and the runtime
  registers it before that call returns, so `CancelRun` finds every step that
  was handed over, one that is still starting included. Nothing else
  remembers a cancel. Starting a step (an image pull) happens after the
  hand-over and holds up no other step and no cancel.
- **Following a step**: the runtime keeps one record per step, from the
  hand-over to its end, and nothing below it keeps another. On k8s,
  `k8sruntime/pipeline.Runtime` looks at the Jobs of its recorded steps
  every 10 s and reports each one that ended or is gone; `k8slauncher` only
  makes API calls and remembers nothing.
- **Interfaces**: `Queue.Add`/`Recover` (a run the queue already tracks is
  left as it is); `Queue.Complete`/`CompleteRecording` (the only result path);
  calls `queue.ExecutionBackend` (`Dispatch`, `Resume`, `CancelRun`),
  implemented by `internal/pipelinedispatch`. `Dispatch` answers at once: an
  error means only that the runtime has no room now, and the step stays ready
  and is offered again. A step that cannot start comes back as a failed
  result, like any other failure.
- **Must not**: know runtime placement details (backends own them).
- **Code**: `internal/queue`, `internal/pipelinedispatch`, `internal/directruntime`,
  `internal/k8sruntime/pipeline`, `internal/pipeline/pipelinedriver/*`.

#### pipelines-scheduler
- **Does**: fires cron/one-shot schedules and claims each tick once.
  Cron is evaluated in UTC; `runlifecycle.NextScheduleTime` is the only
  parser, behind create, deploy, backfill and `GET /schedules/next-runs`,
  and refuses an expression that never fires.
- **Owns**: `schedules` config columns (`internal/schedule` handler);
  `next_run_at`/`last_run_at`/`enabled` via `ClaimRun`, `AdvanceNextRun`,
  `ClaimOneShotRun`, `SetEnabled` (`internal/runlifecycle/schedule.go`).
- **Interfaces**: in-memory alarm index `internal/scheduler` → `FireFunc`.
- **Code**: `internal/schedule`, `internal/scheduler`, `internal/runlifecycle/schedule.go`.

#### pipelines-templates
- **Does**: stores versioned pipeline templates and the source snapshot taken
  from a notebook volume at submit (only when a step reads it); Run/Deploy/Sweep
  from a version by passing its id. Never rewrites the stored YAML. `Service.Submit` saves
  a version for REST and for the MCP tool `piper_save_pipeline_template`, with who saved it
  (`client_id` is set only when an agent did).
- **Owns**: `pipeline_templates`; storage keys `projects/<p>/snapshots/<template>/<version id>/…`
  (`objectkey.Snapshot`). Runs (`runs.template_version_id`) and
  schedules (FK) reference a version; deleting one a schedule references
  answers 409. A snapshot goes with its version.
- **Interfaces**: calls `StartRun` and schedule create through injected deps;
  a submitted version passes the runtime's pipeline gate
  (`ServiceDeps.ValidatePipeline`) before it is stored.
- **Code**: `internal/template`.

#### pipelines-agent
- **Does**: runs inside the workload: fetches sources and inputs, runs the
  step command, uploads outputs, reports the result.
- **Owns**: run artifact keys `projects/<p>/runs/<pipeline>/<run>/<step>/<artifact>/…`
  (writes them through `objectkey.Artifact`, `uploadOutputs` in
  `internal/pipeline/worker/agent/runner.go`), and each attempt's log
  `projects/<p>/runs/<pipeline>/<run>/<step>.<attempt>.log` (`objectkey.StepLog`,
  `steplog.go`); its step workspace under
  `projects/<p>/runs/<pipeline>/<run>/<step>` under its output root; the directories
  steps with `run.reuse_prepare` share, `OutputDir/prepared/projects/<p>/<key>`
  (`internal/prepared`, baremetal only), which the `prepared` retention job deletes
  through `prepared.Purge`. Reads the store
  only from the task file's `access` and refuses to start without it.
- **Interfaces**: task file + step env ([contract-step](#contract-step));
  storage through `/store` with a project token (docker, k8s) or the
  server's own store (baremetal) ([contract-store](#contract-store)).
- **Must not**: know tools or package managers.
- **Code**: `internal/pipeline/worker/agent`, `internal/pipeline/executor`, `internal/srcfetch`,
  `internal/prepared`, `internal/redact`.
- **ADRs**: [0003](../decisions/0003-executor-knows-no-tools.md).

### notebooks
Notebook servers, volumes, history, proxy and agent (MCP) executions.
- **Does**: `notebook.Manager` starts/stops/deletes servers on the runtime;
  `StatusSink` applies driver reports; `execution` runs notebooks
  and cells on the kernel Jupyter keeps for the notebook path. A queued or
  running execution's row has one writer, the goroutine that runs it; a
  cancel signals it.
  Stop only calls the driver, which reports the end; a `failed` notebook
  keeps `failed` and its reason.
- **Owns**: `notebook_servers`, `notebook_volumes`, `notebook_history`,
  `notebook_executions`, `notebook_execution_policy`;
  StatefulSets / containers / processes it starts, on k8s the Job that
  reads the volume of a stopped notebook, and on baremetal the PID, meta and
  log files `internal/hostserver` keeps in `<notebooks_root>/.piper/processes/`.
- **Interfaces**: `notebook.Driver` (`ValidateSpec` is the runtime's only
  gate, `ValidateNewVolume` on the create-volume path; `Logs`, see
  [logs-metrics](#logs-metrics)); MCP tools
  ([contract-mcp](#contract-mcp)), mounted on every execution plane's
  project router with no switch to turn them off; who may run code is the
  project's execution policy (`notebook_execution_policy`, shown with the
  executions on the UI's Agent Access page);
  `GET /notebook-executions/{id}/cells`, the code of an execution in every
  status and its outputs once it ended;
  volume workspace reads used by [templates](#pipelines-templates).
- **Code**: `internal/notebook`, `internal/notebook/dispatch/localdriver{,/k8s}`,
  `internal/notebook/notebookdriver/*`, `internal/notebook/execution`, `internal/mcp`;
  the life of a server on docker and baremetal, shared with [serving](#serving),
  is `internal/hostserver`;
  the history fields and end-status rule it shares with
  [serving](#serving) are `internal/history`.
- **Leaves**: [notebooks](../playbooks/backend/notebooks.md). Its browser
  proxy follows [contract-workload-proxy](#contract-workload-proxy).
- **ADRs**: [0004](../decisions/0004-notebook-execution-is-mcp-only.md).

### serving
Model services.
- **Does**: keeps the deployments of each service. The newest is what is wanted, and a deploy adds
  one; one is there until the driver says that it has ended, and goes to the history when there is a newer
  one; a service is `running` while one of them is. `Manager` puts the commands for a service in order, the
  driver replaces one deployment by another, `StatusSink` writes what it reports of each. A deploy
  resolves `from_artifact.run` (`latest` or an id) once and records it in
  the deployment's `run_id`; Restart redeploys the stored YAML pinned to that run,
  and `on_success.deploy` pins the run that just finished. Only
  `POST /services` re-resolves `latest`; it answers 409 for a name in use
  unless the request says `?replace=true`. The
  driver reports `stopped` when it has stopped a deployment (`failed` stays
  `failed`); there is no `stopping` status.
- **Owns**: `service_deployments` with the view `services`, `service_history`; Deployments / containers / processes, with
  what `run.prepare` installs in them;
  on k8s, one Service and, when the user asks for one, one Ingress per service;
  on baremetal, the PID, meta and log files and the work directory `internal/hostserver` keeps in
  `server.data_dir/serving-processes/`, which `Recover` adopts at startup;
  a service that ended while Piper was not running is started again then.
  Manager adds and deletes rows and writes the runtime fields (`Add`, `Delete`, `SetRuntime`);
  the sink writes status and reason only (`SetStatus`, `End`).
- **Interfaces**: an instance of `folderserver.Driver`, whose drivers run a program
  over a stored folder and know nothing of models (`ValidateSpec`, the runtime's only
  gate; `Deploy` in place of the older deployments, with a `folderserver.Spec` that Manager makes of the ModelService,
  with the folder from `access.HostFolders` / `FetchFolders`: a host folder for
  baremetal/docker or a `/store` fetch for k8s; `Logs`, see
  [logs-metrics](#logs-metrics)); resolves `from_artifact` /
  `from_upload` through `internal/artifact.Resolver` (which folder).
  `run.port` is optional: the driver chooses then, tells the program
  (`PIPER_SERVICE_PORT`) and returns the endpoint; on docker and baremetal the
  one place that gives out ports is `hostserver.Runtime`, for notebooks too.
- **Must not**: hand a workload the store's own URL or credentials; the k8s
  access Secret (`piper-svc-<hash>-access`) is a file on the
  `artifact-download` init container only.
- **Code**: `internal/serving`, `internal/folderserver` (the driver contract, with its
  drivers in `host` and `k8s`), `internal/execplane/service_api.go`,
  `internal/history` and `internal/hostserver` (shared with [notebooks](#notebooks)).
- **Leaves**: [serving](../playbooks/backend/serving.md). Its predict
  proxy follows [contract-workload-proxy](#contract-workload-proxy).

### tensorboard
Looking at the event files a run stored. It runs as a service does and is for something
else, so it has its own kind, rows, routes and page and shares only the code that runs a server.
- **Does**: starts the program of a TensorBoard manifest (`run.prepare`, then `run.command`) over an artifact, restarts it with
  the run it was started from (`tensorboards.run_id`), stops and deletes it. A name in use answers 409. No
  history, events, replacement or `on_success`: it runs until somebody deletes it.
- **Owns**: `tensorboards`; its Deployments / containers / processes, on baremetal with their
  files in `server.data_dir/tensorboard-processes/`. `Manager` creates and deletes the row and
  writes what `Deploy` returned (`SetPlacement`); only the `StatusSink` writes the status.
- **Interfaces**: its own instance of `folderserver.Driver` (`composeFolderDriver`; what keeps
  its servers apart from serving's is in `tensorboardServers`). The program finds the files at
  `$PIPER_LOG_DIR`. Piper knows no command, image or flag of the tool: the UI writes them into the
  manifest.
- **Code**: `internal/tensorboard`, `internal/execplane/tensorboard_api.go`.
- **Leaves**: drivers in [runtime-drivers](../playbooks/backend/runtime-drivers.md), the kind in
  [manifests](../playbooks/backend/manifests.md). Its page is reached by
  [contract-workload-proxy](#contract-workload-proxy).
- **Design**: [tensorboard](../design/tensorboard.md).
- **ADRs**: [0003](../decisions/0003-executor-knows-no-tools.md).

### storage
Artifact store and the workload `/store`.
- **Does**: one object store per installation, always required (startup
  fails without it); finding the folder of an artifact or upload
  (`internal/artifact`); how a workload reaches the store
  (`internal/access`, the `planAccess` owner): a step's store access and
  input/output roots, the folder of a service or a TensorBoard (`HostFolders` / `FetchFolders`: host
  folder, staged under the cache root for a remote store, or a `/store`
  fetch on k8s), project tokens, and the project-scoped `/store` endpoint
  for docker/k8s workloads, for every backend.
- **Owns**: the `storage:` config and the store client; `internal/objectkey`,
  the only code that builds a key (`projects/<p>/…`) or a local path derived
  from one (`OutputDir/work/`, `OutputDir/cache/`); `internal/access` and
  `server.workload_key` (never leaves the server). Each prefix's objects
  belong to the component that writes them (above). Changing `storage.url`
  means the old objects are gone: reads answer 404.
- **Interfaces**: `storage.Store`. No code outside `internal/storage` asks what kind of store it has:
  `HostFolder(key)` says whether a folder is on this host already, `Describe` tells an admin what it is
  (kind, bucket, versioning, free disk), shown by `GET /system/settings` ([federation](#federation)) with the
  store's health, a bounded (5 s) one-level `List` of the projects root.
  The store is configured only in the Member's `storage:` block, applied on
  restart; there is no write or "test a candidate" route.
  Project files (`internal/execplane/files.go`, project admins): a file
  browser over the project's prefix (list one level, download, upload, delete)
  that uses only `storage.Store` and knows nothing of what a folder means.
- **Code**: `internal/storage`, `internal/artifact`, `internal/objectkey`,
  `internal/access` (`/store`, project tokens, step and model plans),
  `internal/execplane/artifacts.go`,
  `internal/execplane/files.go`.
- **Leaves**: [storage](../playbooks/backend/storage.md).
- **ADRs**: [0005](../decisions/0005-storage-configured-in-one-place.md),
  [0009](../decisions/0009-remove-the-legacy-storage-yaml-refusal.md),
  [0007](../decisions/0007-projects-isolate-workload-data.md)
  (project-scoped keys and token, `/store` for every backend).

### logs-metrics
- **Does**: shows the log of a step, service, TensorBoard or notebook server from where its
  runtime keeps it: the pod's, the container's, or on baremetal the file. Only a
  step's log is stored, by its agent, as a file of the run
  ([pipelines-agent](#pipelines-agent)); once stored it is the one shown. Stores
  the metrics of steps in the DB or an external backend (Elasticsearch,
  ClickHouse, InfluxDB), behind one `statsstore.Store`; queries page with an
  opaque, query-bound cursor.
  The value of a metric is its last recorded one: `statsstore.LatestMetrics`
  is the only reduction of a history to one value per step and key, in record
  ID order over every page. A page that lacks the backend's part fails it, so
  a partial history is never ranked.
- **Owns**: `run_metrics` or the configured external backend. No log lines.
- **Interfaces**: `workloadlog.Read` is the one contract for reading a log: a
  line has the reader's opaque cursor, and reading goes on after one. Each
  runtime has one reader: `k8smanifest.ReadPodLog`, `docker.ReadLogs`,
  `processlog.Read`. `Driver.Logs` finds the workload for it.
  `statsapi` answers a log as text and as an SSE stream, for the run, service,
  TensorBoard and notebook handlers, which first find their resource in the project; they run
  on the owner's project router, reached through
  [contract-member-project-relay](#contract-member-project-relay).
  Which log a step shows is decided by `App.stepLog`.
  `statsstore.MetricBackend` is written only by `internal/execplane`, when a step's
  result was applied: `persistTaskMetrics` (`.metrics.json`) and
  `persistLogMetrics` (the `PIPER_METRIC` lines of the stored log), which redact
  before any backend. In the built-in database metrics go with the row
  of their run or project, and earlier by `stats.metrics.retention`. In an external store Piper deletes nothing. Where they are and its state are told by `statsstore.Store.Describe`,
  for `GET /system/settings`.
- **Code**: `internal/statsstore` (contract, external backends, spool),
  `internal/metricstore` (the built-in database backend),
  `internal/workloadlog` (contract, the stored line's format, and `logtest`, its
  contract test), `internal/processlog`, `internal/docker` and
  `internal/manifest/k8s` (the readers), `internal/statsapi` (HTTP reads),
  `internal/execplane/steplog.go`.
- **Design**: [workload-logs](../design/workload-logs.md),
  [log-metric-storage-backend](../design/log-metric-storage-backend.md).

### retention-deletion
- **Does**: periodic TTL jobs and the project delete of the owning
  installation (`App.DeleteProject`, reached through
  [contract-member-rpc](#contract-member-rpc) `DeleteProject`).
- **Owns**: `runs.deletion`, `runs.files_deleted_at` and `project_retention`: one row for a project
  with its two periods (NULL follows the installation, 0 is never); for the rest it calls the owners' delete methods.
- **Parts**: `retention` runs the jobs and logs what each did; it knows
  no data. `rundelete` is the job for runs: it lets the execution store mark those due and not held
  (`Repos.MarkDue`, `MarkOver`), then deletes what is marked, files first and the row last.
  `projectfiles` deletes files and is the only place that knows where they are. A run that a service
  or a TensorBoard uses, one marked Keep and the newest success of a pipeline are kept past their period and `max_runs`.
  The preview (`CountDue`), the reason a run is held (`HeldBy`) and the mark are built from the same conditions. `scripts/check-delete.sh` keeps these apart.
- **Interfaces**: `GET /retention`, `GET /retention/preview`, `PUT /retention` (admin) of a project; `retention` in
  the answer of `GET /runs/{id}` tells when the run goes or why not.
- **Passes** run once an hour, the first a minute after the start.
- **Jobs**: `runs`, `metrics`, one for each table of records of what happened (`execstore.Records`: histories,
  finished run requests and notebook executions, delivered MLflow events; `server.retention.record_ttl`), `prepared`
  (directories of `run.reuse_prepare`, [pipelines-agent](#pipelines-agent)) and, after them, `database_bytes`
  (`store.Conn.ReleaseSpace`: a SQLite file gives its free pages back),
  all given in `execplane.New` (`internal/execplane/execplane.go`).
  They are execution-plane startup work, so a Member runs them too; nothing is registered in `App.Serve`.
  The control plane has a runner of its own, for its records (`controlstore.Audit`: sign-ins and federation
  events; `server.retention.audit_ttl`) and its own `database_bytes`, started in `controlplane.New`. There is no
  orphan sweep: project delete removes the project's rows and its
  `projects/<p>/` prefixes ([deletion](../playbooks/backend/deletion.md#project-delete)).
- **Code**: `internal/retention`, `internal/rundelete`, `internal/projectfiles`,
  `internal/store/records.go`, `internal/store/execstore/deletion.go`, `holds.go` and `records.go`, `internal/projectcleanup` (stops a project's workloads),
  `internal/execplane/project_cleanup.go`.
- **Leaves**: [deletion](../playbooks/backend/deletion.md).
- **ADRs**: [0002](../decisions/0002-no-general-soft-delete.md).

### alerting
- **Does**: matches events against project alert rules and delivers
  notifications.
- **Owns**: `alert_rules` config columns (`alerting.Service`); delivery columns
  `last_*` (`alerting.Engine` through `RecordMatch`, `TryClaimFire` and
  `RecordDelivery`).
- **Rules**: an event rule notifies every matching event, so each emitter
  publishes an event once per occurrence and alerting never deduplicates. A
  metric rule matches recorded points and has a cooldown. `last_error` keeps
  the latest failed or dropped notification; a later success does not clear it.
- **Limit**: alerts pass through in-memory queues (64 events on the bus
  subscription, 256 notifications for 4 delivery workers), so a burst or a
  restart can lose some. A dropped event is logged, a dropped notification is
  recorded on its rule.
- **Interfaces**: subscribes to the in-process event bus ([contract-events](#contract-events)).
- **Code**: `internal/alerting` (rules, handler and the
  delivery engine), `internal/notify`, `internal/event`. Destinations are
  checked by the outbound policy (`internal/outbound`,
  [api-conventions](../playbooks/backend/api-conventions.md#calling-user-entered-urls)).

### integrations
- **Does**: exports pipeline runs to MLflow through a transactional outbox.
- **Owns**: `mlflow_integrations`, `mlflow_experiment_links`, `mlflow_run_links`,
  `integration_outbox_events`.
- **Code**: `internal/integration/mlflow`, `internal/integration/outbox`.
  Tracking URIs are checked by the outbound policy (`internal/outbound`,
  [api-conventions](../playbooks/backend/api-conventions.md#calling-user-entered-urls)).
  The dispatcher runs only where the Member's `integrations.mlflow.enabled`
  is set (off by default); project pages read that switch from the owning
  Member's settings (`GET /api/projects/{p}/system-settings`) and say when
  export is off.
- **Design**: [mlflow-tracking-adapter](../design/mlflow-tracking-adapter.md).

### federation
Home/Member federation: one Home operates several installations, each
driving its own single runtime
([ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md)).
- **Does**: on the Home, routes every project-scoped request to the
  project's owning Member through a Member transport — the in-process
  transport (`membertunnel.InProcess`) for the Local Member, the gRPC
  tunnel for a remote Member — signing a delegation for each call; local
  and remote differ only in transport and signing key (a per-process random
  key, or the key the tunnel connection derived at enrollment). Serves the
  MCP route itself (the MCP Origin/Host policy and CORS at its edge, agent
  token or session, project authorization) and then relays `…/mcp` like any
  project request; the Member never sees an agent token. Accepts Member enrollment over the tunnel
  (TLS by default, with `server.tls` or a self-signed certificate it
  generates in `server.data_dir`; plaintext only with
  `home.allow_insecure_tunnel`) by a mutual, channel-bound proof of the
  Member's token, which never crosses the wire; a second enrollment for a
  live member id is refused; keepalive drops dead connections. Keeps the
  Member directory and audit trail, and reports each Member's connection
  state (`connected`, `disconnected`, `never_connected`) with the directory
  ([design/federation.md#connection-state](../design/federation.md#connection-state)). On every Member, local or remote, the
  Member endpoint (`membertunnel.Endpoint`) verifies each delegation before
  anything runs, and the Member serves relayed requests and the project
  lifecycle RPCs against its own database, runtime and store, and serves its own workload
  listener (`/store`, `/metrics`, `/health`; `App.ServeWorkload`) on
  `runtime.workload_addr` for its own workloads. A remote Member has no
  control listener and rejects `server.http_addr`.
  Every installation tells its own settings, to read (`internal/settings`: sections of labelled values): `GET /api/system/settings` the Home's, and
  `…/federation/members/{m}/settings`, relayed, a Member's. The Home keeps no copy. Of the config it tells what is set and when
  data is deleted, and no secret (`cmd/piper/config/describe.go`); what a part knows of itself comes from its `Describe`
  (store, metrics, database). Each plane's `App.Describe` joins them.
- **Owns**: on the Home (control plane), `federation_members` (the
  configured Members, no connection state), `federation_audit_events`
  (incl. `member.connected` / `member.disconnected`; kept for `server.retention.audit_ttl`) and
  `project_directory.owner_member_id`,
  written once at create (`internal/federation` `Service.CreateProject`) and
  never changed; on a Member (execution plane), `project_mutations`
  (idempotency records for relayed writes, written by the project router's
  `projectclient.RecordMutations` and kept for 24 hours: each claim deletes
  older ones; each carries an operation id, from which the runs it starts
  take their ids) and its `projects` row, created by
  `CreateProject` before the Home writes the directory entry and deleted
  in `DeleteProject`. A relayed request for a project the Member has no
  row for answers 404. Runtime state, not stored: each remote Member's
  connection state (`connected_at`, `disconnected_at`) and the
  runtime it named when it enrolled, owned by the
  tunnel server (`membertunnel.Server.Connection`) in memory, so a Home
  restart makes every remote Member `never_connected` until it enrolls
  again; the Local Member is always `connected`.
- **Interfaces**: [contract-member-rpc](#contract-member-rpc),
  [contract-member-project-relay](#contract-member-project-relay),
  [contract-member-tunnel](#contract-member-tunnel);
  `/api/system/federation/{members,audit-events}` (members carry
  `connection`, `runtime`, `connected_at`, `disconnected_at`), the `federation`
  capability; config `deployment.*`,
  `home.*` (`home.url` https or http, `home.ca_file`,
  `home.allow_insecure_tunnel`), `server.tls` (the tunnel's certificate when
  set); `piper member token`; a Member's workload listener ([contract-store](#contract-store)).
- **Must not**: read or write a Member's repositories, or mount a Member
  handler, on the Home — for the Local Member too (the Home reaches it
  only through the in-process transport and the endpoint; a project path
  the Home does not serve is relayed, so a new Member route can only be
  served by the owner); read the Home's users or directory on a Member
  (actor names are resolved by the UI); dispatch a workload across
  installations ([ADR 0001](../decisions/0001-one-runtime-per-installation.md));
  hold domain rules (the relayed handlers decide); serve or dial the tunnel
  without TLS; key a signature with the enrollment token (it is only the
  HKDF secret of each connection's key); let a new enrollment replace a
  live connection; accept a delegation nonce twice; queue a stream's
  frames beyond its flow-control window; store a Member's connection state
  in a table (the tunnel server is its one owner).
- **Code**: `internal/federation`, `internal/membertunnel` (`endpoint.go`,
  `inprocess.go`, the tunnel `client.go` / `server.go` / `remote.go`,
  connection state `connection.go`,
  enrollment and transport settings `enroll.go`, stream flow control
  `framequeue.go`),
  `internal/memberclient`, `internal/projectclient`,
  `internal/execplane/member.go` (the Member implementation behind
  the endpoint), `internal/execplane/{member_project,system}.go`, the
  NoRoute relay (`relayProject`) and the system relay (`relaySystem`) in
  `internal/controlplane/router.go`, `proto/member.proto`,
  `cmd/piper/commands/server.go`
  (home and member modes). `internal/tunnelproxy` is shared with the
  notebook, serving and TensorBoard proxies; the streaming relay follows
  [contract-workload-proxy](#contract-workload-proxy).
- **Leaves**: none yet.
- **Design**: [federation](../design/federation.md) (today's design and its
  gaps).
- **ADRs**: [0001](../decisions/0001-one-runtime-per-installation.md),
  [0006](../decisions/0006-federate-installations-for-several-runtimes.md).

### store
DB repositories and migrations (SQLite, Postgres), one database per plane
([ADR 0010](../decisions/0010-separate-control-and-execution-planes.md)).
- **Does**: implements every `Repository` interface; owns no business rule.
  `controlstore.Open` opens the control database and returns
  `controlstore.Repos` (project directory, federation; `DB()` for the auth
  factory, whose user, session and membership repositories live in
  `controlstore/{sqlite,postgres}` too); `execstore.Open` opens the
  execution database and returns `execstore.Repos` (everything else).
  `internal/store` itself is plane-neutral (`DBConfig`, `Conn`,
  `Open(cfg, plane)`, migrations). Each plane's components get only
  their own handle. No FK or join crosses the planes. `store/listsql` builds
  the statement of every list, and declares what each searches and sorts by.
  A SQLite file is made with `auto_vacuum=INCREMENTAL`; an older one is rewritten once at the start, so that
  `Conn.ReleaseSpace` can give the space of deleted rows back.
- **Owns**: the two migration sets, each with its own goose version table
  (`goose_control_version`, `goose_execution_version`), so both can migrate
  one shared Postgres database.
- **Code**: `internal/store` (`controlstore`, `execstore`, `sqlite`, `postgres`, `migrations`, `repotest`).
- **Leaves**: shares [deletion](../playbooks/backend/deletion.md) (FKs) with
  [retention-deletion](#retention-deletion).

### ui
React app embedded in the binary.
- **Owns**: no server state. The current project is the one in the URL,
  else the last project route opened (in memory, per signed-in user), else
  the landing project (`default` if listed, else the first in server order).
- **Experiment comparison** (`features/runs/comparison.ts`) uses the
  server's `step_inputs`. Highlight changes from each step's own defaults.
  Show metrics first, then varying inputs, then constant inputs.
  What a metric means comes from the runs' `metric_definitions`
  (`metricCatalog` in `chart.ts`): its label, order, unit and which end is good.
  The newest run that declares a name wins, and a declaration for `step/name` goes
  before one for the name. A metric is called without its step while that is
  clear. `lib/unit.ts` writes numbers with their unit and differences of
  percentages in percentage points; tooltips have more digits than labels.
  Differences Only hides parameters equal across all readable runs. Compare
  typed JSON by step and key, ignoring object key order and distinguishing
  missing values from null. Sort by metric over the values shown, with the
  API's order, not with a second request, and keep the baseline by run ID.
  Call a run by its name, else by the end of its ID, and by both when two
  compared runs share a name (`runLabels`).
  A run whose metrics failed to load shows Unavailable, not a missing value.
  Show current minus baseline only when both have the same step and metric.
  The list's panel and the page `experiments/{name}/compare` show the same
  table (`useExperimentComparison`, `ExperimentRuns`). The page adds charts
  (`features/runs/chart.ts`, `@loykin/chartkit`) over the rows and the baseline
  of the table: every metric as bars ranked from the best run on, every parameter
  that varies as a number against a chosen metric, and two metrics against each
  other. Which end of a metric is good is what the pipeline declares, or else
  guessed from its name (`goalOfField`), and can be changed. Learning curves draw each metric recorded more than once, by
  the order of its records; only they have a query of their own (`GET
  /runs/{id}/metrics`), for the first ten runs of the table. A run without the
  value is left out and counted, never drawn as zero. An axis takes numbers only,
  not a text that looks like one. The baseline, what is good and the chosen fields
  are in the page's URL. A chart defect is
  fixed in chartkit, not worked around here.
- **Arranged charts** ([pipelines-experiment-charts](#pipelines-experiment-charts);
  `chartBoard.ts`, `ChartBoard.tsx`) replace those of the page once somebody saved
  some; the default ones stay one press away. DashboardKit holds the panels, their
  places and the draft of the one being changed; the page gives it the rows it has
  already read, so there is no datasource. Editing starts from what the page shows
  and has an engine of its own, thrown away on Cancel. Two types have several
  metrics, stacked or side by side: their runs stand as in the table, since none
  is best, and a run that lacks some is counted. A chart that names a file draws
  that table of each run (`tables.ts`, `RunTables.tsx`; `GET /runs/{id}/tables/{path}`),
  read when it is drawn: side by side on the same axes, the baseline first, and a run
  that has none says why. Nothing is added up. A chart of type `output` shows a file
  as it is (`RunOutputs.tsx`), which the section Outputs also does for a file chosen in
  the URL; of a notebook only the cells tagged `compare`. The page as a
  whole, description and charts, goes out and comes in as a file (`pageFile.ts`); an
  import opens in the editor and is stored by its Save. The saved form is Piper's own
  contract, not DashboardKit's config. Below 900 px the charts stand in one column
  and cannot be edited.
- **File preview** (`shared/filePreview.ts`, `FilePreviewDialog`) is one
  dialog for run artifacts and project files, chosen by the file's name. What
  a file holds never runs in Piper's page: a report runs in a sandbox apart
  from it, and a notebook (`shared/notebook.ts`) shows its stored cells and
  outputs with scripts and outside requests stopped, as is Markdown.
- **Does**: every page has one place in the sidebar (`frontend/src/nav.ts`).
  Role-aware: the caller's role in a project is the `role` on the project
  list (`useProjectRole`), and `useCan()(op)` compares it with the
  operation's minimum role from `src/lib/projectRoles.gen.ts`, generated
  from openapi.yaml's `x-piper-role` and `x-piper-browser-routes`; an
  action the role does not allow is not rendered. `useIsSystemAdmin` is the
  one system-admin check. `ProjectLayout` shows a notice for a project not
  in the caller's list and for a route whose operation
  (`staticData.requires`, else its sidebar item's `requires`) the role does not allow; `SystemLayout` shows one
  to a non-system-admin on a system route; a page whose sidebar item needs
  a server capability the server lacks shows one too, as does a page an
  item gates on its own (`gated`: the agent token pages need
  `agent_tokens`, which trusted mode lacks). The project list and
  the identity are cached and refetched by one rule (`staleAccess.ts`): a
  403 refetches both, a 401 the identity, a 404 under `/api/projects/` the list. A different
  signed-in user starts with an empty query cache and a fresh project
  provider.
  System pages (Settings, Users, Federation Members) are system routes
  outside a project and sit only in the System group; a Member-scoped page
  (Settings: what the Member runs with) picks the Member with `?member=`.
  Settings draws the sections it gets and knows none by name; its Home tab shows the Home's own. The project's files
  (Files, Notebook Volumes) are project pages in the Data group; Files
  is for project admins. Models (Service) lists the project's uploads: models made
  outside Piper, which only a service reads. The API and YAML call them uploads. A run's artifact opens the deploy form, or for
  event files the TensorBoard form, filled in from the address. Both forms are made of the same
  parts (`RunArtifactFields`, `RuntimeFieldset`, `EnvironmentSection`, `shared/workloadForm.ts`), and neither knows the other. One log viewer (`features/log-viewer`) takes a log's stream
  address: the run page and the service, TensorBoard and notebook panels show it. The
  example pipeline (`features/pipelines/example.ts`) is an
  ordinary template the UI submits: from the first account screen, New Project
  or the Templates page of a project without it. Agent Access
  (Development) holds the agents' notebook executions, the pipeline runs they
  asked for and, on its Connect
  tab, the project's MCP endpoint, client setup and agent tokens; a token's
  secret is shown once, on the create page, and kept nowhere. Creating a
  token follows the caller's `membership_role`, not `role`: a system admin
  who is not a member is told to add themselves.
- **Code**: `frontend/`, `internal/ui`.
- **Leaves**: [frontend README](../playbooks/frontend/README.md),
  [data-and-api](../playbooks/frontend/data-and-api.md),
  [routing](../playbooks/frontend/routing.md),
  [ui-and-styling](../playbooks/frontend/ui-and-styling.md),
  [resource-pages](../playbooks/frontend/resource-pages.md),
  [forms](../playbooks/frontend/forms.md), [polling](../playbooks/frontend/polling.md).

### verification
Not a code component: how any change is proven.
- **Leaves**: [backend testing](../playbooks/backend/testing.md),
  [frontend testing](../playbooks/frontend/testing.md),
  [adversarial QA](../playbooks/qa/adversarial-qa.md).

## Shared writers (known)

State written by more than one place today. A design that touches one of
these must say how it avoids making it worse.

| State | Writers | Note |
|---|---|---|
| `notebook_servers` | `StatusSink` (`ApplyStatusReport` for live reports, `FinishRun` for stopped/failed; `internal/notebook/status.go`); `Manager` (`SetRuntime`, `SetStatus`, `StartRun`; `internal/notebook/manager.go`) | Split by column, as designed: a report writes the status and its reason, `Manager` what `Driver.Start` returned. `Manager` writes `starting` and nothing after it; `FinishRun` ends only a live run, so `failed` keeps its reason |
| `service_deployments` | `Manager` (`Add`, `SetRuntime`, `Delete`); `StatusSink` (`SetStatus`, `End`) | Split by column, as designed: after the row is written `starting`, only the sink writes `status` |
| `projects/<p>/runs/<pipeline>/<run>/…` artifact keys | agent writes (`uploadOutputs`); a docker/k8s workload of project `p` through `/store` PUT (`access.Tokens.RegisterStore`); `internal/execplane/artifacts.go` deletes (`objectkey.Run`); project delete removes `objectkey.Project` | Keys built only in `internal/objectkey`. A baremetal step runs as the server's OS user and is not isolated (overview §3.3) |
| `alert_rules`, `schedules` | Config columns by the handler; runtime columns by the engine / runlifecycle | Split by column, as designed |

## Contracts

Boundaries between components. Each has one authoritative home; read it
there.

| Node | Contract | Producer → consumer | Defined in |
|---|---|---|---|
| <a id="contract-manifest"></a>contract-manifest | Pipeline / Notebook / ModelService / TensorBoard YAML | user, UI, templates → `internal/manifest`, domain parsers | [manifests](../playbooks/backend/manifests.md); stored specs carry no compatibility: [ADR 0008](../decisions/0008-no-pre-release-compatibility.md) |
| <a id="contract-step"></a>contract-step | Task file (incl. `access`: store URL + token) + step env; argv carries only file paths and the input/output roots | dispatch backends (`access.PrepareStep` on `access.DirectSteps` / `StoreSteps`) → agent / user command | [pipelines#step-contract](../playbooks/backend/pipelines.md#step-contract); [ADR 0003](../decisions/0003-executor-knows-no-tools.md) |
| <a id="contract-store"></a>contract-store | `PUT`/`GET /store/*key`, `GET /store/?list=1&prefix=…` + project token (`ppt1.<p>.<mac>`); key or prefix must be under `projects/<p>/` (else 403), no token 401, no `DELETE` | docker/k8s workloads (steps; the `artifact-download` init container of a k8s service or TensorBoard) → `internal/access` on the installation that runs them, served only on its workload listener (`runtime.workload_addr`; the Home process's own or a Member's), never on `server.http_addr` | [storage#configuration-and-reachability](../playbooks/backend/storage.md#configuration-and-reachability); [ADR 0005](../decisions/0005-storage-configured-in-one-place.md), [ADR 0007](../decisions/0007-projects-isolate-workload-data.md) |
| <a id="contract-rest"></a>contract-rest | REST API | `internal/controlplane` (Home routes and relays), `internal/execplane` (Member routers) + domain handlers → UI, CLI, clients. `GET /api/system/federation/members` joins the directory with each Member's connection state from the Home's routing (`membertunnel.Remotes`); the UI disables a Member that is not `connected`. The Home serves `GET`/`POST /api/projects/{p}/agent-tokens` and `DELETE …/agent-tokens/{id}` when the auth composition issues agent tokens (`GET /api/capabilities` `agent_tokens`); only the create's `201 AgentTokenCreated` carries the secret. Every 4xx/5xx body is the `Error` schema (`httpx.ErrorResponse`); every definition (YAML, params) in a response is returned as stored ([ADR 0012](../decisions/0012-definitions-are-returned-as-stored.md)); spec enums match their Go constants (contract tests in `internal/execplane/openapi_*_test.go`) | [openapi.yaml](../reference/openapi.yaml), [api-conventions](../playbooks/backend/api-conventions.md) |
| <a id="contract-db"></a>contract-db | DB schema and migrations | [store](#store) → every repository caller | `internal/store/migrations/{control,execution}/{sqlite,postgres}`, each set with its own goose version table; no cross-plane FK; FK rules in [deletion](../playbooks/backend/deletion.md); a change is a new file, a released one is not edited: [ADR 0014](../decisions/0014-schema-changes-are-new-migration-files.md) |
| <a id="contract-runtime-driver"></a>contract-runtime-driver | Pipeline / notebook / folder server (serving, tensorboard) driver interfaces and result reporting; below the last two on docker and baremetal, `hostserver.Engine` | managers, queue → k8s / docker / baremetal drivers, picked once in `internal/execplane/runtime_composition.go` | [runtime-drivers](../playbooks/backend/runtime-drivers.md); [ADR 0001](../decisions/0001-one-runtime-per-installation.md); [execution model](execution-model.md) |
| <a id="contract-mcp"></a>contract-mcp | MCP tools and resources for notebook execution, read tools for templates, experiments, runs, step logs and run artifacts, as text or as rows of a table (contents only while the project's `artifact_contents` is on), a tool that saves a template version, one that starts a stopped notebook server, tools that ask for or cancel runs of a saved template version, and tools that read and save an experiment's charts, over Streamable HTTP at `/api/projects/{p}/mcp` only: POST carries JSON-RPC, GET answers 405 (`Allow: POST`, no standalone SSE stream), DELETE ends the caller's own session (204; any other session id 404); only a successful `initialize` opens a session. Auth: an agent token or the session credential as the bearer, checked on the Home after its Origin/Host edge check; a browser on an `mcp.allowed_origins` origin gets its preflight answered and `Access-Control-Allow-Origin` (no credentials mode). `initialize` negotiates: a supported requested version is answered as is, any other with the newest; a missing, null or empty `protocolVersion` is refused (-32602) and opens no session; supported `2025-11-25` and `2025-06-18`. The session keeps the negotiated version, and every later request (POST, DELETE) must carry exactly it in `MCP-Protocol-Version`, else 400. A POST body is one JSON-RPC message; a batch array answers Invalid Request (-32600) | MCP clients → the Home's MCP route → `internal/notebook/execution/mcp` (protocol in `internal/mcp`; the run tools in `internal/pipeline/run/mcptools`) | [ADR 0004](../decisions/0004-notebook-execution-is-mcp-only.md), [notebooks#access](../playbooks/backend/notebooks.md#access) |
| <a id="contract-events"></a>contract-events | In-process event bus of one execution plane | queue, managers, `internal/execplane` → alerting, and the project event stream `GET /api/projects/{p}/events` on the Member router (SSE, that project's events only; the Home relays it to the owner over the HTTP stream). Infra events have no HTTP consumer. Publishing never waits: a subscriber more than 64 events behind loses the event, and the bus logs its type | `internal/event` (no playbook yet) |
| <a id="contract-member-rpc"></a>contract-member-rpc | Project lifecycle calls (`memberclient.Client`): `CreateProject` (idempotent: the owner creates its own `projects` row before the Home writes the directory entry; an unreachable Member fails it and the Home answers 503), `DeleteProject` (the whole project delete on the owning Member, including its own `projects` row; an unreachable Member fails it and the Home answers 503), and the per-call delegation signature (`SignDelegation` / `VerifyDelegation`: keyed with the transport's delegation key, bound to a random nonce that the Member endpoint accepts once within the 60 s lifetime). No other typed call exists: every other project request, the run domain included, is HTTP over [contract-member-project-relay](#contract-member-project-relay). Calls are not retried | Home: the project `BeforeCreate` / `BeforeDelete` hooks (`internal/controlplane/router.go`) through `memberclient.RoutingClient` and a Member transport (`membertunnel.InProcess` for the Local Member, the tunnel for a remote one; both sign every call) → Member: `membertunnel.Endpoint` verifies, then the execution plane's `member` (`internal/execplane/member.go`) | `internal/memberclient` (`client.go`, `auth.go`), `internal/membertunnel`; [design/federation.md#trust-model](../design/federation.md#trust-model); home: [federation](#federation) |
| <a id="contract-member-project-relay"></a>contract-member-project-relay | One project API relay: every project request is one HTTP stream (`projectclient.StreamClient.ServeProjectHTTP`). Bodies, `Range` and other request headers (minus Piper's credentials), response status and headers, downloads and SSE pass through unbuffered; the Home bounds a body only by the 4 GiB blob ceiling and the owner's router applies each route's limit (JSON 1 MiB). Every non-GET/HEAD request carries an `Idempotency-Key` (the caller's, or one the Home adds); the owner's router checks the route's role (`project.NewRoleRoutes`), then records it in `project_mutations` (`projectclient.RecordMutations`): same actor, key and request → the stored response, whatever its status, same key with a different request or from another actor → 409, same key still in progress → 409; a record lives 24 hours; a key over 128 characters → 400. A refused request leaves no record. A claimed request runs to its end even when the client, the Home or the tunnel goes away. The Home's own 503 and 502 are not recorded. A request whose first attempt died is run again under the same operation id (`projectclient.OperationID`), which ends the id of the run `POST /runs` starts. Uploads and files (their bodies are files), MCP (its creating tools carry their own `idempotency_key`), the event stream and the browser proxies are not recorded. Over the tunnel each stream direction is flow controlled by a 1 MiB credit window, so a slow consumer stalls only its own stream | Home: the relay step `relayToOwner` (`internal/controlplane/router.go`), run by the NoRoute handler `relayProject` for every project path the Home does not serve and by the MCP route, for Local and remote owners alike → Member: `membertunnel.Endpoint` (verifies the delegation, its method, path and query), then `newMemberProjectRouter` (`internal/execplane/member_project.go`), which mounts every project domain, the run domain included, at the public path the Home relays unchanged: the JSON API (MCP and the event stream included) under `/api/projects/{p}/…`, the browser proxies under `/projects/{p}/…`; the other form answers 404 | `internal/projectclient`; [design/federation.md#routing](../design/federation.md#routing); home: [federation](#federation) |
| <a id="contract-member-tunnel"></a>contract-member-tunnel | gRPC stream `MemberTunnelService.Connect`, TLS by default (the Home's `server.tls` or its generated certificate; the Member verifies the chain only with `home.ca_file`), plaintext (h2c) only with `home.allow_insecure_tunnel`, with keepalive: enrollment in four frames — the Member's `MemberEnrollment` (ids, nonce, `runtime.type`), the Home's `MemberEnrollmentChallenge` (nonce, channel binding: TLS exporter or none), the Member's `MemberEnrollmentProof`, the Home's `MemberEnrollmentAccepted` (its proof); proofs and the connection's delegation key are derived with HKDF-SHA256 from the token and the transcript, and the token never crosses the wire — or a refusal (`PermissionDenied`, `AlreadyExists` for a member id with a live connection), RPC command/response frames, HTTP stream open/data frames with per-direction credit (`window_update`) | Member: `membertunnel.Client` ↔ Home: `membertunnel.Server` | [`proto/member.proto`](../../proto/member.proto); [design/federation.md#trust-model](../design/federation.md#trust-model); home: [federation](#federation) |
| <a id="contract-workload-proxy"></a>contract-workload-proxy | What a browser request forwarded out of Piper carries: Piper's credentials (auth cookies, `Authorization`) are removed by `tunnelproxy.StripPiperCredentials`, everything else is kept | notebook, serving and TensorBoard proxies (`tunnelproxy.ServeReverseProxy`) and the streaming relay (`tunnelproxy.ServeHTTP`) → workload / Member | `internal/tunnelproxy`; [api-conventions#proxies-to-workloads-and-members](../playbooks/backend/api-conventions.md#proxies-to-workloads-and-members) |

Leaves attach to the contract node, not to a component: `manifests` →
contract-manifest, `api-conventions` → contract-rest and
contract-workload-proxy, `runtime-drivers` →
contract-runtime-driver.

## Cross-cutting concerns

Every design answers each row ([design template](../design/README.md#template)).

| Concern | Question | Owning doc |
|---|---|---|
| Project scoping | Is every new row and key under one project, and does another project's id answer 404? | [overview §2.1](overview.md#21-names), [api-conventions](../playbooks/backend/api-conventions.md) |
| Deletion / cascade | What removes it when its parent (run, notebook, project) goes? Does `projectcleanup` need a step? | [deletion](../playbooks/backend/deletion.md), [retention-deletion](#retention-deletion) |
| Status machines | Which single writer moves each status? Does it add to [shared writers](#shared-writers-known)? | [execution model](execution-model.md), [notebooks](../playbooks/backend/notebooks.md#lifecycle-and-history), [serving](../playbooks/backend/serving.md#manager) |
| Runtimes | Does it work on baremetal, docker and k8s, and recover after restart? | [runtime-drivers](../playbooks/backend/runtime-drivers.md), [overview §3.3](overview.md#33-trust-boundary-per-runtime) |
| Retention | Does it grow without bound? Which TTL job removes it? | [deletion](../playbooks/backend/deletion.md) |
| Auth / roles | Which project role reads and which writes? Does a workload get anything new? | [api-conventions](../playbooks/backend/api-conventions.md), [notebooks#access](../playbooks/backend/notebooks.md#access), [overview §3.1](overview.md#31-what-a-workload-receives) |
| Storage backend | Does it work with the built-in store, `file://` and `s3://`, from inside a container? | [storage](../playbooks/backend/storage.md) |
| Outbound calls | Does the server call a URL a user entered? Is it checked and dialled only through `internal/outbound` (`scripts/check-outbound.sh`)? | [api-conventions](../playbooks/backend/api-conventions.md#calling-user-entered-urls) |
| Remote Member | Does it work when the project is owned by a remote Member: the request relayed, the workload run on that Member's runtime against its database and store? | [design/federation.md](../design/federation.md), [ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md) |
