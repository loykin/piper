# Control/Execution Plane Split

> Status: Accepted — implementation in progress

Change request for a new [overview §8](../architecture/overview.md#8-order)
step, placed before federation trust and transport (now step 7).
Decision: [ADR 0010](../decisions/0010-separate-control-and-execution-planes.md)
(Accepted), which refines
[ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md).
Line numbers below are at commit `0f694fc` plus the working tree of
2026-12-06.

## Problem

Piper has two roles. The **control plane** (Home role) holds users, login,
roles and membership, the project directory, the UI and `/api`, and routes
each project to its owner. The **execution plane** (Member role) runs
workloads, owns project data (runs, notebooks, services, uploads, templates,
storage objects) and serves the workload routes `/store`, `/metrics` and
`/health`. Today the split is only logical. The Home and its Local Member
are one `*app.App` over one database, one router and one listener, and
the Home takes shortcuts into the execution plane wherever the owner is
local. Each shortcut is a path that remote Members do not take, so bugs
appear on one side only. Evidence:

1. **Workloads reach `/api`.** `registerWorkloadRoutes(r, true)`
   (`internal/app/serve.go:325`) mounts `/store` on the Home's main router,
   and `runtime.workload_url` points at that listener
   (`deploy/k8s/piper.yaml:24`, port 8080). In trusted mode
   `authenticateUser` passes every request and `project.Require` grants
   admin (`internal/project/context.go`, `Require` with a nil authorizer). A
   docker or k8s workload can therefore call
   `GET /api/projects/<other>/…` through its own `workload_url` and read
   any project. The project token and `/store` scoping (ADR 0007) are
   bypassed one path over.
2. **Local projects never cross the boundary.** `relayRemoteProjectHTTP`
   (`serve.go:363`) and `relayRemoteProject` (`serve.go:433`) call
   `c.Next()` when the owner is `member-local`, so the Home's own
   `registerMemberProjectRoutes` handlers (`serve.go:289`) serve the request
   against the Home's repositories. With no `home.tunnel_addr`,
   `opt.ProjectMember` is nil (`cmd/piper/commands/server.go:runHomeMode`)
   and both relays are skipped for every project. The run domain goes
   through `memberclient.Client`, but `NewLocalMemberClient`
   (`serve.go:234`) is called directly. It has no signature and no
   verification (`memberclient_local.go`, `withProjectContext`), while a
   remote Member verifies every call (`membertunnel/client.go:handle`,
   `verifyCall`).
3. **One row, two writers.** `projects` is both the Home's directory entry
   (`federation.Service.CreateProject`, `internal/project` handler,
   `ensureDefaultProject` at `piper.go:604`) and the Member's execution
   anchor (`ensureExecutionProject` at `memberclient_local.go:397`,
   `App.DeleteProject` in `project_cleanup.go`, `ensureSystemProject` at
   `piper.go:621`, `runWithConfiguredBackend` at `piper.go:929`). It is
   listed in [shared writers](../architecture/components.md#shared-writers-known),
   and project delete relies on a hidden rule: the Home's directory delete
   is "a no-op on the shared database". `project_members` (control plane)
   and every execution table use the same `projects(id)` FK
   (`00021_auth.sql`, `00001_core_tables.sql`).
4. **The Member's project row is created lazily.** `ensureExecutionProject`
   runs only in `DoProjectRequest` and `ServeProjectHTTP`
   (`memberclient_local.go:304`, `:378`). It does not run for the typed run
   RPCs. By code reading (not reproduced), when the first request for a new
   remote project is `POST /runs`, `runs.SubmitRun` writes
   `run_submissions` (since removed), whose `project_id` FK (`00034_run_submissions.sql`)
   has no parent on the Member. The e2e tests hide this because they seed
   the Member's row by hand (`membertunnel_e2e_test.go:31`).
5. **Execution startup work runs only in the Home's `Serve`.**
   `viewers.MarkStaleFailed` and the `viewer_expired` retention job are
   registered in `App.Serve` (`serve.go:110`, `:115`).
   `App.ServeWorkload`, the Member's entry point, never registers them,
   so a remote Member never fails stale viewers or expires old ones.
6. **The execution plane reads control-plane state.** The notebook
   execution handler resolves `*_by_username` through
   `p.cfg.Auth.UserDirectory` (`member_project.go:123`,
   `internal/notebook/execution/handler.go:attachActorNames`). The lookup works
   for local projects and returns nothing on a remote Member, which runs
   trusted. The MCP Origin/Host policy (`cfg.MCP`,
   `internal/notebook/execution/mcp/handler.go:72`) is evaluated on the Member
   against headers the browser sent to the Home. Locally it sees the real
   `Host`; through the buffered relay, which forwards `Origin` but not
   `Host`, it does not.
7. **The control plane reads execution-plane state.** `/events` streams
   the in-process hub that the queue and managers publish to
   (`eventsHandler`), so local projects get events and remote ones do not
   (G8). `/metrics` on the Home collects `runs.ListRunsAcrossProjects` and
   `queue.Stats()` (`piperCollector`). `/api/system/settings`,
   `/api/system/storage/settings` and `/api/system/credentials`
   (`routes_access.go:registerAdminRoutes`, `serve.go` system credential
   group) describe and manage the Home's own runtime and store only (G10).
8. **A Home without a runtime cannot exist.** `validateRuntime`
   (`cmd/piper/config/validate.go`) requires `runtime.type`, `app.New`
   requires a store, and `runHomeMode` always registers `member-local`
   (`SyncFederationMembers`).

## Non-goals

- Enrollment hardening, bounded frame queues and the other step-6 items
  (G6, G7); see [Auth on the execution plane](#5-auth-on-the-execution-plane).
- User records on Members (the user part of G10).
- Running the planes as separate binaries. One binary keeps both roles,
  and the default deployment still runs both in one process.
- Network policy between workloads and the user listener (ADR 0007 §4).
- Moving projects between Members.

## Design

### 1. Boundary rule

**The control plane reaches the execution plane only through the Member
boundary: project-lifecycle RPCs (`memberclient.Client`) and the project
relay (`projectclient.StreamClient`). Local and remote differ only in
transport.** The Home holds no execution-plane repository, manager, store,
event hub or handler. The Member does not read the Home's users,
directory or sessions. Structure enforces both rules, not review.

- **Packages.** `internal/app` splits into three composition roots:
  - `internal/controlplane`: users and auth, directory, federation
    directory and tunnel server, UI, `/api`, the relay.
  - `internal/execplane`: runtime, queue, managers, store, `access`, the
    Member project router, the workload listener, `DeleteProject` and
    `CreateProject`.
  - `internal/app`: bundles the two. It builds an `execplane.App`, wraps
    it in a Member endpoint and hands the control plane only the
    in-process transport.
  A lint (`scripts/check-plane-imports.sh`, run by `make lint` and
  implemented with `go list -deps`) fails when `internal/controlplane`
  imports `internal/execplane` or any execution domain package
  (`internal/queue`, `internal/access`, `internal/runlifecycle`,
  `internal/storage`, `internal/notebook…`, `internal/serving…`, `internal/viewer`,
  `internal/template`, `internal/schedule`, `internal/pipeline/run`), and the reverse
  for `internal/auth` and `internal/federation`.
- **Member endpoint** (`internal/membertunnel/endpoint.go`, new). This is
  the Member-side half of today's `membertunnel.Client`, extracted:
  `verifyCall` and `dispatch` for RPC frames, and `verifyCall` plus the
  method/path/query match and `ServeProjectHTTP` for HTTP streams
  (`client.go:handleHTTPOpen`). The gRPC client (`membertunnel.Client`)
  becomes a transport that feeds frames into the endpoint.
- **In-process transport** (`internal/membertunnel/inprocess.go`, new).
  It implements the same Home-side interfaces as `remoteMemberClient`. It
  signs every call with `SignDelegation` exactly as `remote.go:call` does,
  encodes the same envelope (`encodeCall`) and calls the endpoint
  synchronously. HTTP streams pass the real `http.ResponseWriter` and
  request to the endpoint, with no framing, after the same
  `signedHTTPPayload` and `tunnelproxy.StripPiperCredentials`. The signing
  key is 32 random bytes generated per process at startup and never stored
  or configured. The ref is `{home.id, member-local, p}`.
- `localMemberClient` (`memberclient_local.go`) becomes the unexported
  Member implementation inside `internal/execplane`. Only the endpoint can
  reach it. `NewLocalMemberClient` (internal and root `piper.go:171`) is
  deleted.

**Home routing.** The Home registers only control-plane routes. Every other
path under `/api/projects/{p}/` and `/projects/{p}/` belongs to the owner.
The Home serves these from one relay handler, mounted as the engine's
`NoRoute` handler for those two prefixes. The handler resolves the project
from the directory and the caller's role (`project.Require`, refactored
into a function both callers share), then relays to the owner. It is fail
closed by construction: the Home has no Member handlers, so a new Member
route can only ever be served by the owner. A path the owner does not know
answers 404 there. The Home's `limitRequestBody` applies only the 4 GiB
blob ceiling to relayed requests. The owner's router applies per-route
limits, as `newMemberProjectRouter` already does with `isBlobRoute`.

Control-plane routes under a project are `GET` and `DELETE
/api/projects/{p}` and `/api/projects/{p}/members…`. With
[decision 1](#decisions) as taken, that is all of them.

#### Recommended: one relay for project APIs (decision 1, accepted; built in S6d)

The run domain moves to the Member router like every other domain.
`run.Handler` is registered by `newMemberProjectRouter` and calls the run
lifecycle directly. On the Home it is replaced by the relay. Then:

- **One relay transport.** The streaming relay (`ServeProjectHTTP`)
  carries every project request. The buffered relay is deleted:
  `relayRemoteProject`, `projectclient.Client.DoProjectRequest`,
  `Request`/`Response`, `MethodProjectRequest`, and the request and
  response header allowlists.
- **Idempotency moves into the Member router.** Recording `Idempotency-Key`
  in `project_mutations` becomes Member-router middleware
  (`projectclient` mutation middleware, moved from `DoProjectRequest`).
  The Home still adds a key to every non-GET request that lacks one. Blob
  routes (uploads) skip recording: an upload is write-once by name and
  answers 409.
- **`memberclient.Client` shrinks to project lifecycle**: `CreateProject`
  (new, §2) and `DeleteProject`. The typed run methods, their DTOs
  (`dto.go`), dispatch entries, `remote.go` methods, the 6-second
  `SubmitRun` reconnect retry (`routing.go`) and the 512 KiB range
  emulation for artifact download (`remote.go:ServeArtifact`) are
  deleted. Artifact downloads and the log SSE stream
  (`/runs/:id/steps/:step/logs/stream`) stream straight through the relay.
- **The Home imports no domain handler.** The plane lint can include
  `internal/pipeline/run`.

Trade-offs. For: one transport and one fail-closed rule. Every project
request takes the same path for local and remote owners, so G8 and G9 close
as a by-product (events and MCP are plain project routes on the streaming
relay; §7). It deletes the most code. Against: it changes
[contract-member-rpc](../architecture/components.md#contract-member-rpc) and
[contract-member-project-relay](../architecture/components.md#contract-member-project-relay)
at once. The lost `SubmitRun` retry is replaced only by the idempotency
key, so a client that gets the Home's 503 for an unreachable Member retries
with the same key. G7 (unbounded
frame queues) now covers all remote project traffic.

The alternative keeps the typed run RPC and the buffered relay and only
routes local owners through them (the in-process transport implements
`memberclient.Client`, `projectclient.Client` and `StreamClient`). It is a
smaller change, but it keeps three transports and the Home's route-group
knowledge of which paths are buffered. Decision 1 took the recommendation;
slice S6d below built it.

#### Inventory of direct Home → execution access

Each row's "Moves to" is the design above. "Deleted" means the path is
removed (ADR 0008).

| # | Where today | What it touches | Moves to |
|---|---|---|---|
| 1 | `serve.go:289` `registerMemberProjectRoutes` on the Home; relay bypass at `:433` | All Member domains for local projects, Home repos | Deleted from the Home. Only `newMemberProjectRouter` mounts it; reached through the relay |
| 2 | `serve.go:287` `registerUploadRoutes(uploadRelayAPI)`; bypass at `:363` | `uploads`, store | Same as 1 |
| 3 | `serve.go:320` `proxyAPI` with `RegisterProxyRoutes` | Notebook, serving and viewer proxies | `/projects/{p}/…` handled by the relay (`NoRoute`) |
| 4 | `serve.go:234` `NewLocalMemberClient(p)` default; standalone `opt.Member == nil` | Run domain, unsigned | In-process transport; with decision 1, the run domain is relayed |
| 5 | `serve.go:289-317` `startRun`/`startSweep` closures for templates | Run submit via the Member client from Home-mounted template handlers | Deleted; the Member router's own closures (`member_project.go:newMemberProjectRouter`) remain |
| 6 | `project.Require(p.repos.Project, …)` (`serve.go`, `routes_access.go`) | Shared `projects` row | Reads `project_directory` (§2) |
| 7 | `ensureDefaultProject` (`piper.go:604`) | Shared row | Control plane: directory entry plus `CreateProject` on the Local Member, only when one exists (§4) |
| 8 | `ensureSystemProject` (`piper.go:621`), `runWithConfiguredBackend` (`piper.go:929`) | Shared row | Execution plane's own `projects` (§2) |
| 9 | `ensureExecutionProject` (`memberclient_local.go:397`) | Lazy Member row | Deleted; replaced by `CreateProject` (§2) |
| 10 | `WithBeforeDelete` (`serve.go:249`) plus the directory delete as a "no-op on the shared database" | Shared row | Unchanged call to `DeleteProject`; the directory delete is a real delete of another table |
| 11 | `registerWorkloadRoutes(r, true)` (`serve.go:325`) | `/store`, `/metrics` on the user listener | Workload listener only (§3) |
| 12 | `piperCollector` on the Home's `/metrics` | `runs`, queue | Workload listener's `/metrics` (§3); the control listener's `/metrics` has no execution collector |
| 13 | `/events` → `eventsHandler` | In-process event hub | `GET /api/projects/{p}/events` on the Member router (§7) |
| 14 | `/api/system/settings`, `/api/system/storage/settings{,/test}` (`registerAdminRoutes`) | `cfg.Runtime`, `storageURL`, store | Member-scoped system routes (§7) |
| 15 | `/api/system/credentials` (`serve.go`, `credential.NewHandler` with `SystemContext`) | `credentials` of the reserved `system` project | Member-scoped system routes (§7) |
| 16 | `execution.NewHandler(…, UserDirectory)` (`member_project.go:123`) | Control-plane users read from the execution plane | Lookup deleted; the UI resolves names (§7) |
| 17 | MCP Origin/Host policy on the Member (`cfg.MCP`) | Browser-facing edge check made by the execution plane | Home edge (§7) |
| 18 | `cfg.Auth.Factory(AuthDependencies{DB: repos.DB()…})` (`piper.go`) | Same database handle as execution repos | Control repos (§2) |
| 19 | `App.Serve` registering `MarkStaleFailed` / `viewer_expired` (`serve.go:110-115`) | Viewer state | Execution-plane start (`execplane.New`); fixes problem 5 |
| 20 | `SyncFederationMembers` always adding `member-local` (`server.go:runHomeMode`) | — | Adds it only when a Local Member exists (§4) |
| 21 | Root `Piper.Handler(extra)` → `newRouter` with a local client | Everything above | Returns the control-plane handler; new `Piper.WorkloadHandler()` for embedders (§3) |

Unchanged and plane-neutral: `/ui/*`, `/`, `/api/capabilities`, and
`/custom/*path` (the empty JupyterLab CSS stays on the control listener,
because browsers request it from the Home's host).

The library execution API on the root package (`Run*`, `StartRun`,
`DeployService`, `CleanupProjectLiveResources`, and others) is
execution-plane API for embedders. It calls `execplane.App` directly and
writes no directory row. That is by design: it is not a Home path.

### 2. Data ownership

| Plane | Tables |
|---|---|
| Control | `project_directory` (new: `id`, `name`, `description`, `owner_member_id`, `created_at`, `updated_at`), `project_members` (FK → `project_directory`), `users`, `auth_sessions`, `login_history`, `federation_members`, `federation_audit_events` |
| Execution | `projects` (narrowed to `id`, `created_at`; the parent of every project-owned row and the input of the project token), `runs`, `steps`, `run_metrics`, `logs`, `schedules`, `pipeline_templates`, `notebook_*`, `kernel_sessions`, `services`, `service_history`, `viewers`, `uploads`, `credentials`, `credential_values`, `alert_rules`, `mlflow_*`, `integration_outbox_events`, `project_mutations` |

- **No shared row, no cross-plane FK.** The directory entry and the Member's
  `projects` row are different tables with one writer each. On the Home,
  `project_directory` is written only by the project handler: create
  through `federation.Service.CreateProject` (audited) and delete, plus
  `ensureDefaultProject` in bundled mode. On each Member, `projects` is
  written only by `CreateProject`, `DeleteProject` and the
  execution-plane seeds (`system`, and the embedder `Run` default).
  `name`, `description` and `owner_member_id` live only in the directory.
  The Member never needs them, and the same value is not stored twice.
- **`memberclient.Client.CreateProject(ctx, auth, ref) error`** (new;
  `membertunnel.MethodCreateProject`). It is idempotent: an existing row
  answers success and keeps its `created_at`. `POST /projects` resolves
  the owner, calls `CreateProject` on the owner, and then writes the
  directory row in the audit transaction. An unreachable owner answers 503
  and nothing is written on the Home. A failure after the owner has
  created its row leaves an empty Member row. A repeated create with the
  same id adopts it. A create with a different id never sees it. This is
  recorded as a limitation, with no sweep (P5). Problem 4 disappears: the
  Member row exists before the directory lists the project.
- **Migrations.** There are two migration sets with their own goose
  version tables: `internal/store/migrations/{control,execution}/{sqlite,postgres}`,
  each squashed to a baseline (ADR 0008: an old `data_dir` starts fresh).
  `store.Repos` splits into `store.ControlRepos` and `store.ExecutionRepos`.
  The control plane is handed only the first, the execution plane only
  the second. A control-plane-only Home runs only the control set; a
  Member runs only the execution set.

**Physical database (decided, 2026-12-06).** Each plane opens its own
database from its own config block and never receives the other's handle.
This matches a remote topology exactly: the bundled process is two planes
that happen to share a process, not one database with a convention.

- SQLite: two files under the data directory by default, `control.db`
  and `execution.db`.
- Postgres: each plane has its own DSN. The two DSNs may name different
  databases, or the same one: the table sets are disjoint and each
  migration set has its own goose version table, so both migrate and run
  independently against one database too.
- A control-plane-only Home opens only the control database; a Member
  opens only the execution database.
- Cost: two files or DSNs to back up and two connection pools in the
  bundled process. No FK or join crosses the planes, so nothing else
  changes. The config keys are settled in S6b (one block per plane; the
  current top-level `db_path`/`db_driver`/`db_dsn` are replaced, not
  aliased — ADR 0008).

### 3. Network entry points

- **The execution plane always has its own listener.** `execplane.App`
  serves only `/store` (docker and k8s), `/metrics` and `/health` on it
  (`registerWorkloadRoutes`, today's `ServeWorkload`), also inside the
  Home process. The control listener (`server.http_addr`) serves no
  workload route. `runtime.workload_url` must reach the workload listener.
  On baremetal, the listener serves `/metrics` and `/health` only.
- **Config (open decision 3).** Recommended: one new key,
  `runtime.workload_addr`, the bind address of the workload listener.
  The server sets its default to `:8081`. It is used the same way by every
  execution plane, bundled or member mode. Member mode stops using
  `server.http_addr` and rejects it, because a Member serves no control
  listener. In the bundled process, `workload_addr` must differ from
  `server.http_addr` (validated). `server.tls` applies to both listeners
  (one certificate per installation). The alternative keeps a Member on
  `server.http_addr` and adds a bundled-only key. That is one key fewer,
  but the same listener would then be configured by different keys
  depending on mode.
- **`/metrics`.** Each listener serves `/metrics` and takes only
  `server.metrics_token`. On the workload listener it serves the
  run/queue collector and the process registry; on the control listener,
  the process registry only. The system-admin-session path and the
  `homeSessions` parameter of `registerWorkloadRoutes` are deleted. No UI
  code calls `/metrics` (checked: `frontend/src`).
- **k8s** (`deploy/k8s/server.yaml`, `piper.yaml`, `README.md`,
  `install.sh`). The container gets a second port, `workload: 8081`, and a
  second Service, `piper-workload`, that exposes only that port.
  `runtime.workload_url` becomes
  `http://piper-workload.piper.svc.cluster.local:8081`. The `piper-server`
  Service (UI, `/api`) keeps 8080. Probes use `/health` on both ports.
  Workloads can still open connections to `piper-server`. With auth on,
  they hold no session. In trusted mode, anyone who reaches
  `server.http_addr` is admin, and the docs say so (trusted mode is for
  local development; bind `server.http_addr` to `127.0.0.1` there). The
  structural fix is that the address a workload is given carries no
  `/api`.
- **Root API.** `Piper.Handler(extra)` returns the control-plane handler.
  The new `Piper.WorkloadHandler()` returns the workload router for
  embedders that run their own `http.Server`. `Piper.Serve` starts both
  listeners when a Local Member exists. `Piper.ServeWorkload` stays for
  member mode.

### 4. Control-plane-only Home

- **Config.** Home mode with `runtime.type` empty means no Local Member.
  `validateDeployment` then requires `home.tunnel_addr` and at least one
  `home.members` entry ("a Home without a runtime needs at least one
  Member"). It rejects the execution-plane keys, which would otherwise be
  silently ignored: `runtime.*`, `storage.*`, `stats.*`, `notebook.*`,
  `notebook_execution.*`, `integrations.*`, `outbound.*`,
  `mcp.session_ttl`, `server.workload_key`, `server.secret_encryption_key`,
  `server.retention.*` and `server.schedule.*`. Member mode rejects the
  control-plane keys `server.http_addr`, `server.auth_signing_key`,
  `server.allow_insecure_trusted_mode`, `home.tunnel_addr`, `home.members`
  and `mcp.allowed_*`.
- **Secrets.** `EnsureServerSecrets` generates only the running planes'
  keys. Control: `auth_signing_key` and `metrics_token`. Execution:
  `secret_encryption_key`, `workload_key` and `metrics_token`.
- **Startup.** `NewPiper` builds `controlplane.New`, adding
  `execplane.New` and the in-process transport only when `runtime.type` is
  set. Member mode builds only `execplane.New`; the `Auth: Trusted` stub
  for Members (`cmd/piper/commands/config.go`) is deleted.
  `SyncFederationMembers` lists `member-local` only when a Local Member
  exists.
- **Owner default.** The owner resolver is built by `runHomeMode`. With a
  Local Member, an empty `owner_member_id` means `member-local`. Without
  one, an empty `owner_member_id` answers 400 ("owner_member_id is
  required: this Home has no Local Member"). The frontend create form
  already requires it (`ProjectCreatePage.tsx`). With no Local Member,
  `ensureDefaultProject` does not run, so the Home starts with an empty
  directory. `ProjectSelector` and the root route show an empty state
  (S6e).

### 5. Auth on the execution plane

- The Local Member receives exactly what a remote Member receives: an
  `AuthContext` signed per call over `{home, member, project, actor, role,
  operation, payload hash, issued-at, expiry}`, verified by the same
  endpoint code (`verifyCall`, `VerifyDelegation`). The Member injects
  `project.Context{Role: signed role}` and the actor identity, as
  `ServeProjectHTTP` does today. Route roles are enforced on the Member
  router (`project.NewRoleRoutes`), which with decision 1 now includes runs.
- The `AuthContext` comment ("the in-process Local Member does not need a
  network-bound signature", `memberclient/client.go`) is removed.
- System-scoped calls (§7) carry an empty `ProjectID` and role admin. The
  Home issues them only behind `requireSystemAdmin`. The Member's
  `/system` group accepts only delegations with an empty `ProjectID`.
- **Step 7 (done)** closed G6: each connection signs with its own key
  derived at enrollment (the in-process key stays a per-process random
  key; the tunnel's transport and enrollment are now a zero-config TLS
  tunnel and a channel-bound proof that never sends the token,
  [federation.md#trust-model](federation.md#trust-model)), a second live
  enrollment is refused,
  and each delegation carries a nonce the endpoint accepts once. It also
  closed G7: each stream direction is flow controlled by a credit window
  ([federation.md#trust-model](federation.md#trust-model)).

### 6. Shared code on both sides

The relay handler, the endpoint and the Member router are the same code for
local and remote owners. The only differences are the transport
(`inprocess.go` versus `remote.go` plus `client.go`) and the signing key
(per-process random versus enrollment token).

### 7. Remaining crossings

- **Events (closes G8).** `/events` is deleted. The Member router serves
  `GET /api/projects/{p}/events` (SSE from its hub, filtered to the project),
  relayed like any project path. Infra events have no HTTP consumer
  (`eventsStreamURL` in `frontend/src/features/runs/api.ts` is unused) and
  stay in-process for alerting. openapi: `/events` → `/api/projects/{p}/events`.
- **System routes (closes the credential part of G10).**
  `/api/system/federation/members/{m}/settings`,
  `…/storage/settings`, `…/storage/settings/test` and `…/credentials…`
  are relayed with the system delegation to Member `m`'s router, which
  mounts its `registerAdminRoutes` and the `system`-project credential
  handler under `/system`. `/api/system/settings`,
  `/api/system/storage/settings*` and `/api/system/credentials*` are
  deleted. The UI's storage, system and credential pages gain a Member
  selector, which defaults to `member-local` when it exists
  (open decision 4).
- **Actor names.** `execution.NewHandler` loses its `UserDirectory`. The
  API returns actor ids only (`*_by`), and `*_by_username` is removed from
  the DTO and openapi. The UI resolves names from
  `GET /api/projects/{p}/members` (control plane).
- **MCP edge (open decision 5).** The Origin/Host policy moves to the
  Home. A control-plane middleware checks `mcp.allowed_origins` and
  `mcp.allowed_hosts` on relayed `…/mcp` requests, against the request the
  client actually sent. The Member's MCP handler keeps protocol and
  session handling only. MCP rides the streaming relay with everything
  else (closes G9).

## Tree nodes changed

- [api](../architecture/components.md#api): splits into the control-plane
  and execution-plane composition roots plus the bundling root. It loses
  ownership of the default project row (now two rows, one per plane).
  Interfaces: the control listener (`server.http_addr`) and the workload
  listener (`runtime.workload_addr`). The [package-layout](../playbooks/backend/package-layout.md)
  leaf gains the plane import rule.
- [projects-auth](../architecture/components.md#projects-auth): owns
  `project_directory` (not `projects`) and `project_members`. Project
  create calls `CreateProject` on the owner before writing the directory.
- [federation](../architecture/components.md#federation): the Local Member
  is reached only through the in-process transport and the endpoint.
  "Must not" gains: no Member handler, repository or hub on the Home; no
  user directory on a Member. It owns the in-process signing key and,
  with decision 1, no typed run RPC.
- [store](../architecture/components.md#store): two migration sets and
  two repository sets.
- [retention-deletion](../architecture/components.md#retention-deletion):
  `viewer_expired` and `MarkStaleFailed` run at execution-plane start.
- [notebooks](../architecture/components.md#notebooks): execution API
  without usernames; MCP without the Origin/Host check.
- Contracts: [contract-member-rpc](../architecture/components.md#contract-member-rpc)
  (adds `CreateProject`; with decision 1 it holds only lifecycle methods),
  [contract-member-project-relay](../architecture/components.md#contract-member-project-relay)
  (local owners too; with decision 1 streaming only, with idempotency on
  the Member router), [contract-store](../architecture/components.md#contract-store)
  (served only on a workload listener, also in the Home process),
  [contract-events](../architecture/components.md#contract-events)
  (`/events` → project events through the relay),
  [contract-rest](../architecture/components.md#contract-rest) (events,
  system routes, `*_by_username`).
- [Shared writers](../architecture/components.md#shared-writers-known):
  the `projects` row is removed.
- Leaves: [storage](../playbooks/backend/storage.md) (workload listener,
  `runtime.workload_addr`), [runtime-drivers](../playbooks/backend/runtime-drivers.md)
  (`workload_url` reaches the workload listener), [deletion](../playbooks/backend/deletion.md#project-delete)
  (no shared row; the owner deletes `projects` and the Home deletes the
  directory entry), [testing](../playbooks/backend/testing.md) (route tests
  run over both transports; plane lint), [api-conventions](../playbooks/backend/api-conventions.md)
  (relay section).
- [design/federation.md](federation.md): Roles table (Local Member
  transport, control-plane-only Home), Ownership table (system credentials
  move to the Member column), Routing table, Gaps (G8, G9 and part of G10
  closed here; the unresolved "P5: G11" line removed). The
  [overview](../architecture/overview.md) gets the new §8 step and §3.1's
  Member bullet ("every execution plane serves its own workload
  listener").

## State: new or changed owners

| State | Owner | Parent and name | Readers |
|---|---|---|---|
| `project_directory` row | projects-auth (control) | installation; `project_directory(id)` | Home relay (owner lookup), authorizer |
| `projects` row (execution) | execution plane (`CreateProject`, `DeleteProject`, seeds) | installation; `projects(id)` | `access.Planner` (`created_at`), FKs |
| `project_members` | projects-auth | `project_directory` | authorizer |
| In-process delegation key | bundling root (`internal/app`) | process memory | in-process transport, endpoint |
| `runtime.workload_addr` | execution plane config | — | `execplane` |

There is no second writer anywhere. The existing `projects` shared-writer
row is removed, not narrowed.

## Interfaces changed

- `memberclient.Client`: adds `CreateProject`. With decision 1 it drops
  the run methods. Producer: Home relay and project handler. Consumer: the
  Member endpoint. Defined in `internal/memberclient`.
- `projectclient`: with decision 1, `StreamClient` only, plus the mutation
  middleware.
- `membertunnel`: `Endpoint` (new), `NewInProcess` (new), `Client` as a
  gRPC transport over `Endpoint`, `MethodCreateProject`.
- `internal/project`: `Repository` (directory) and an execution
  `projects` repository with `Create(id)`, `Get`, `Delete`, `List`.
  `Require` delegates to a shared `Resolve`.
- REST: `/events` removed; `/api/projects/{p}/events`;
  `/api/system/federation/members/{m}/…` replaces `/api/system/{settings,storage/settings,credentials}`;
  `*_by_username` removed. `reference/openapi.yaml` and
  `frontend/src/lib/openapi.gen.ts` change together.
- Root package: `NewLocalMemberClient` removed; `WorkloadHandler` added.

## Interactions with existing features

- [x] Project scoping: the boundary walk runs through the relay for both
      transports. Another project's id → 404 from the owner.
- [x] Deletion / cascade: unchanged order (owner, then directory). The
      directory delete is now a real delete. `project_members` cascades
      from `project_directory`.
- [x] Status machines: no status moves. Viewer stale/expiry now also runs
      on remote Members (problem 5).
- [x] Runtimes: all three. Baremetal's workload listener has no `/store`.
      Recovery runs in `execplane.New`, unchanged.
- [x] Retention: unchanged jobs, now registered by the execution plane
      only.
- [x] Auth / roles: roles are enforced on the Member router for every
      project route. Workloads get nothing new and lose `/api` on their
      address.
- [x] Storage backend: unchanged; `/store` moves listener only.
- [x] Remote Member: this is the point of the change. Local and remote
      share every line except the transport.

## Conflicts with principles and ADRs

- P4: one routing rule (the owner serves every project path the control
  plane does not own) replaces three route groups and two "is it local?"
  checks.
- P5: the shortcuts are removed, not guarded. That covers the Home-mounted
  Member handlers, `NewLocalMemberClient`, `ensureExecutionProject`, the
  shared row, `/events`, the Home's system routes and, with decision 1,
  the buffered relay and the typed run RPC.
- ADR 0006 is refined, not reversed: [ADR 0010](../decisions/0010-separate-control-and-execution-planes.md)
  (Accepted). ADR 0001 is unchanged (each execution plane drives one
  runtime). ADR 0007 is unchanged (every execution plane serves its own
  `/store`). ADR 0008 applies: squashed migrations, and an old `data_dir`
  starts fresh.

## Alternatives

- **Keep the logical split and patch the shortcuts** (for example, refuse
  `/api` from workload source addresses). Rejected: it is a guard around
  the wrong structure, and the next local-only path brings the next
  one-sided bug.
- **Loopback gRPC for the Local Member** (a real tunnel over `bufconn`).
  Full fidelity, but every local upload is framed in 32 KiB chunks through
  the unbounded queues (G7), with no benefit over calling the same
  endpoint directly.
- **Keep the typed run RPC and the buffered relay** (decision 1, option
  B). See [§1](#recommended-one-relay-for-project-apis-decision-1-accepted-built-in-s6d).
- **Explicit per-domain relay routes on the Home** instead of `NoRoute`.
  The Home would have to list Member route prefixes, so a new top-level
  Member resource would answer 404 until the list is edited. gin does not
  allow a `*rest` catch-all beside `/members` under the same parameter
  segment.
- **One database for both planes in the bundled process** (two migration
  sets in `server.db`). Rejected: nothing would stop a cross-plane join
  or a handle passed across, and the bundled process would differ from a
  remote topology.

## Test plan

- **Plane lint**: `scripts/check-plane-imports.sh` in `make lint`.
- **Route boundary**: `TestProjectBoundaryContract` and
  `TestProjectBoundaryContractThroughHomeRelay` become one table test over
  {in-process, gRPC loopback} transports, driving the Home router. Add
  `TestHomeRegistersOnlyControlPlaneRoutes`, which lists the Home engine's
  routes against an explicit allowlist (directory, members, auth, system,
  federation, UI).
- **Fail closed**: `TestRemoteMemberRouteGroupFailsClosedForNewPath` is
  rewritten. A route added only to the Member router answers from the
  owner for a local and for a remote owner.
- **Listeners**: `TestWorkloadListenerServesOnlyWorkloadRoutes`. On the
  workload address, `/api/projects/…`, `/ui/`, `/projects/…/notebooks/…/proxy`
  → 404, in trusted mode too (the reported bug). On the control address,
  `/store/…` → 404. `/metrics` on both takes the token and rejects a
  session.
- **Auth**: the in-process transport rejects a tampered role, project,
  operation or payload, and an expired delegation (the
  `membertunnel/auth_test.go` cases run over both transports).
- **Lifecycle**: `TestCreateProjectCreatesOwnerRowFirst`, and an
  unreachable owner → 503 with no directory row.
  `TestSubmitRunAsFirstRequestOnRemoteMember` (problem 4) without seeding
  the Member row. Viewer expiry runs on a member-mode App (problem 5).
- **Config**: a control-plane-only Home without `home.members` → error;
  `storage:` with an empty `runtime.type` → error; member mode with
  `server.http_addr` → error; `workload_addr` equal to `http_addr` → error.
- **e2e** (tag `e2e`): `membertunnel_e2e_test.go` and
  `member_workload_e2e_test.go` unchanged in intent. A new
  `TestE2E_ControlPlaneOnlyHomeWithMember` (Home without a runtime plus a
  baremetal Member): create with owner → run → artifact download → delete;
  create without owner → 400.
- **Golden e2e**: per runtime with the two listeners
  (`workload_url` on the workload port); k8s with the new Service.
- **openapi**: `TestOpenAPIMatchesRegisteredRoutes` compares the spec with
  the union of the Home's routes and the Member router's routes (under
  `/api`).
- **Adversarial QA**: a docker step in trusted mode calls `/api` on its
  `workload_url` and on the Home's address. The first must 404. The
  second is the documented trusted-mode limit.

## Rollout notes

- An old `data_dir` and database start fresh, because the migrations are
  squashed into two sets (ADR 0008).
- Config: `runtime.workload_addr` is new, with default `:8081`.
  `runtime.workload_url` must point at it. Member mode drops
  `server.http_addr`.
- k8s: new container port and new `piper-workload` Service; update
  `workload_url`.
- Embedders that mounted `Piper.Handler` to serve `/store` must also serve
  `Piper.WorkloadHandler`.

## Implementation slicing

New overview §8 step **6, Control/execution split**. Today's steps 6–9
become 7–10. Step 10 (boundary e2e) adds the control-plane-only Home
topology. Each slice is its own PR and lands with its checks.

- **S6a Workload listener everywhere.** Fixes problem 1 first, alone.
  Files: `internal/app/serve.go` (`Serve` starts both listeners;
  `registerWorkloadRoutes` off the main router; `homeSessions` removed;
  viewer startup moved out of `Serve` into `New`), `internal/app/config.go`
  (`WorkloadAddr`), `cmd/piper/config/{schema,validate}.go`,
  `cmd/piper/commands/{server,config}.go`, root `piper.go`
  (`WorkloadHandler`), `config/piper.yaml`, `deploy/k8s/*`, storage and
  runtime-drivers playbooks, `examples/frontend-e2e`. Checks: listener
  test, `/metrics` token test, viewer expiry on member mode, docker/k8s
  e2e, golden.

  Status: done. As built:
  - `App.WorkloadHandler` (root `Piper.WorkloadHandler`) is the workload
    router: `/store` (docker, k8s), `/health`, `/metrics` with the
    run/queue collector. `registerWorkloadRoutes` and its `homeSessions`
    parameter are deleted. `App.ServeWorkload` serves it on
    `runtime.workload_addr` (`Config.Runtime.WorkloadAddr`, default
    `:8081`, `app.DefaultWorkloadAddr`) with `server.tls`. `App.Serve`
    runs the control listener (`server.http_addr`, default `:8080`) and
    `ServeWorkload` together; either stopping stops the other.
  - The control router (`App.Handler`) has no `/store`. It keeps `/health`
    and a `/metrics` with the process registry only (`promhttp.Handler`).
    `/metrics` takes only `server.metrics_token` on both listeners
    (`metricsAuth()`); without a configured token it is closed.
  - Viewer startup work moved into `app.New`: `viewer_expired` is
    registered with the other retention jobs and `MarkStaleFailed` runs
    after run recovery, so it runs on a Member and for embedders that never
    call `Serve`.
  - CLI: `runtime.workload_addr` (loader default `:8081`).
    `server.http_addr` has no loader default any more, so member mode can
    reject it (`validateDeployment`); home mode falls back to `:8080`
    (`cliconfig.HTTPAddr`) and rejects `runtime.workload_addr` equal to the
    effective `server.http_addr`.
  - k8s: container port `workload: 8081`, Service `piper-workload`;
    readiness probes `/health` on `http`, liveness on `workload`;
    `workload_url: http://piper-workload.piper.svc.cluster.local:8081`.
    The golden k8s harness rewrites the `piper-workload` host per namespace;
    the k8s e2e manifest adds the same port and Service; golden docker,
    golden baremetal, binary e2e, the examples and `examples/frontend-e2e`
    (`--workload-addr`, default `127.0.0.1:18081`) bind the workload
    listener to their own port.
  - Checks: `TestWorkloadListenerServesOnlyWorkloadRoutes` (real `Serve`,
    trusted mode: a valid project token on the workload listener gets 404
    for `/api/projects/…`, `/api/projects`, `/ui/` and a notebook proxy
    path; the control listener answers 404 for `/store` GET and PUT),
    `TestMetricsAuthAcceptsMetricsTokenOnly` (both listeners; a system-admin
    session, a project token and the workload key get 401; the collector
    only on the workload listener), `TestNewRunsViewerStartupWorkWithoutServe`,
    `TestValidateDeploymentMemberRejectsHTTPAddr`,
    `TestValidateHomeRejectsWorkloadAddrEqualToHTTPAddr`,
    `TestLoaderListenerDefaults`; the docker Member e2e now sets
    `Runtime.WorkloadAddr`.
- **S6b Two state owners.** Files: `internal/store/{store.go,migrations,sqlite,postgres,repotest}`
  (two sets, `project_directory`, narrowed `projects`), `internal/project`,
  `internal/federation` (directory insert), `internal/memberclient`
  (`CreateProject`), `internal/membertunnel` (method, dispatch, remote),
  `internal/app/{piper,serve,memberclient_local,project_cleanup}.go`,
  `cmd/piper/commands/config.go` (auth factory on control repos). Delete
  `ensureExecutionProject`. Checks: repository suites, FK test
  (`project_members` → `project_directory`), lifecycle tests, remote
  first-request test, `membertunnel_e2e_test.go` without seeding.

  Status: done. As built:
  - Migrations: `internal/store/migrations/{control,execution}/{sqlite,postgres}/00001_baseline.sql`;
    the old numbered sets are deleted. `store.Migrate(ctx, db, driver, plane)`
    runs a goose `Provider` per plane with its own version table
    (`goose_control_version`, `goose_execution_version`), so both planes
    migrate the same Postgres database independently. The execution
    baseline keeps the previous final schema except `projects`, narrowed to
    `id`, `created_at`.
  - Store: `store.OpenControl(DBConfig)` → `ControlRepos{Directory,
    Federation}` and `store.OpenExecution(DBConfig)` → `ExecutionRepos`
    (every execution repository); both expose `DB()`, `Executor()`,
    `Driver()`, `Close()`. `store.Open`, `OpenPostgres` and `Repos` are
    deleted. `project.Repository` is the directory
    (`sqlite|postgres.NewDirectoryRepo`); the new
    `project.ExecutionRepository` (`Create(ctx, id)` idempotent, `Get`,
    `List`, `Delete`) is the execution row (`NewProjectRepo`), used by
    `internal/access` and `internal/runlifecycle`.
  - Config: `server.db.control` and `server.db.execution`, each with
    `driver`, `path`, `dsn` (`app.Config.DB`, `app.DBConfig{Control,
    Execution}`). SQLite defaults to `<data_dir>/control.db` and
    `<data_dir>/execution.db`. `server.db.driver|path|dsn` are unknown keys
    now; `app.Config.DBPath|DBDriver|DBDSN` and the embedder `Repos` option
    are deleted. Member mode rejects `server.db.control`.
  - Seam at S6b, removed in S6e: an execution-only App flag (set by
    member mode, not a YAML key) opened only the execution database. S6e
    replaced it with plane packages and `app.NewMember`.
  - The auth factory gets the control database (`AuthDependencies.DB` is
    `ControlRepos.DB()`); `piper user` opens only the control database.
  - `memberclient.Client.CreateProject` (local: `App.CreateProject`;
    `membertunnel.MethodCreateProject`, dispatch, remote client;
    `RoutingClient`). `internal/project.Handler.WithBeforeCreate` runs after the
    duplicate-id check (409) and before the directory write; an error
    answers 503. `serve.go` wires it to `CreateProject` on
    `owner_member_id`.
  - `ensureExecutionProject` is deleted. `localMemberClient`'s
    `DoProjectRequest` and `ServeProjectHTTP` answer 404 for a project the
    Member has no row for (`requireExecutionProject`).
  - Bundled startup: the execution plane seeds `system`; the control plane
    (`ensureDefaultProject`) calls `App.CreateProject(default)` and then
    writes the directory entry. `runWithConfiguredBackend` uses
    `App.CreateProject`.
  - Checks: `DirectoryRepoSuite`, `ExecutionProjectRepoSuite`,
    `FederationRepoSuite` (directory entry) on SQLite and Postgres;
    `TestPlaneMigrationsAreDisjoint`, `TestProjectMembersReferenceDirectory`
    (SQLite and Postgres); `TestPlaneMigrations_Postgres` (each set on an
    empty database, both on one database, twice);
    `TestSharedDSNPlanesWork_Postgres`; `TestNewEnsuresDefaultProject`,
    the execution-only database test (`TestNewMember` since S6e),
    `TestValidateDatabaseConfig`,
    `TestBundledProjectCreateAndDeleteWriteBothPlanes`;
    `TestDispatchCreateProject`; in `membertunnel_e2e_test.go` projects are
    created through `POST /api/projects` with no seeding,
    `TestMemberTunnelSubmitRunEndToEnd`'s first project request is
    `POST /runs`, and the delete test checks the Member row and the
    directory entry and a 503 for an unreachable owner on create; config
    tests for the removed keys, the plane blocks and member mode.
  - Recorded limitation: a create whose directory write fails after the
    owner's `CreateProject` leaves an empty row on the owner; a repeated
    create with the same id adopts it ([deletion](../playbooks/backend/deletion.md#project-delete)).
- **S6c One boundary for local owners.** Files: `internal/membertunnel`
  (`endpoint.go`, `inprocess.go`, `client.go` over the endpoint),
  `internal/app/{serve,member_project,memberclient_local}.go` (the Home
  mounts no Member handler; `NoRoute` relay; `NewLocalMemberClient`
  deleted), root `piper.go`, `cmd/piper/commands/server.go` (one routing
  client, local plus tunnel), `internal/notebook/execution/handler.go` (no
  user directory), the MCP edge middleware, events route, frontend actor
  names. Checks: boundary table test over both transports, Home-route
  allowlist, fail-closed test, in-process auth tests, openapi union.
  Status: done. As built:
  - `membertunnel.Endpoint` (`endpoint.go`) is the Member side of both
    transports: `Call` verifies a delegation (`verifyCall`: key, home,
    member, method, expiry, payload hash) and dispatches it; `OpenHTTP`
    verifies a stream delegation and serves only the signed method, path
    and query (otherwise 403). The tunnel `Client` (`NewClient(cfg,
    member, project)`) and `InProcess` both feed it; neither verifies on
    its own.
  - `membertunnel.InProcess` (`inprocess.go`) is the Local Member's
    transport: the same `rpcMethods` (typed RPCs and `DoProjectRequest`,
    shared with the tunnel in `remote.go`) sign with a 32-byte random key
    made when the transport is built; errors cross the RPC error encoding
    so callers see the tunnel's sentinels; HTTP streams strip Piper
    credentials and pass the caller's writer. `membertunnel.Transport` is
    the interface both implement; `Server.Client` returns it.
  - `NewLocalMemberClient` and `piper.LocalMemberClient` are deleted. The
    App builds its own transport (`localTransport`); member mode calls
    `App.RunMemberTunnel` / `piper.(*Piper).RunMemberTunnel`.
    `ServeOption{Member, ProjectRef, ProjectMember}` are replaced by
    `RemoteMembers` (the tunnel server, `membertunnel.Remotes`), `ProjectOwner` and `HomeID`.
    The Local Member gets a signed delegation exactly like a remote one,
    and works without `home.tunnel_addr`.
  - The Home router (`newRouter`) mounts only control-plane routes:
    auth, users, the project directory and membership, federation, system
    settings and credentials (moved behind the relay in S6e) and, at S6c, the run domain over
    the typed RPC (moved to the Member router in S6d).
    `r.NoRoute(relayProject)` relays every other
    `/api/projects/{p}/…` and `/projects/{p}/…` path: authenticate,
    `project.Authorize` with a viewer floor, the MCP Origin/Host edge
    check for `…/mcp`, then the owner's transport (503 when unavailable).
    Uploads, `/events` and the browser proxies stream; the rest is
    buffered (≤ 1 MiB, 413 above; `Idempotency-Key` added). Other
    unmatched paths keep gin's 404.
  - Events: `/events` is deleted. The Member router serves
    `GET /api/projects/{p}/events` (SSE, that project's events, no infra
    events) and the UI subscribes to `/api/projects/{p}/events`.
    `tunnelproxy` now flushes streamed bodies of unknown length, and the
    tunnel cancels the Member request when the Home's stream ends.
  - The execution handler has no user directory; `*_by_username` fields
    are deleted from the API. The UI resolves actor names from the
    project's members (and the user list for system admins)
    (`frontend/src/features/notebook-executions/actors.ts`).
  - The MCP handler's `AllowedOrigins` config and Origin check are
    deleted; the Home checks `mcp.allowed_origins` / `allowed_hosts` at
    its edge (`piperMCP.OriginHostPolicy`), and the buffered relay does
    not forward `Origin`.
  - `project.Authorize(c, repo, authorizer, projectID, minRole)` is the
    role check for a project id that is not a route param; `Require` wraps
    it.
  - Checks: `TestEndpointRejectsForgedCallsOverBothTransports`,
    `TestEndpointHTTPStreamIsBoundToTheSignedRequest`,
    `TestInProcessDelegatesTheHomeDecision`,
    `TestTunnelHTTPStreamEndsTheMemberRequestWithTheHomeRequest`
    (`internal/membertunnel`); `TestProjectBoundaryContract` (in-process
    and tunnel), `TestProjectAPIRelaysToTheOwnerOverBothTransports`,
    `TestHomeRelayFailsClosedForANewMemberRoute`,
    `TestHomeRegistersOnlyControlPlaneRoutes`,
    `TestHomeRelayChoosesTheStreamForUploadsEventsAndProxies`,
    `TestHomeRelayBoundsBufferedBodies`, `TestHomeChecksTheMCPEdge`,
    `TestProjectEventsStreamThroughTheHome` (both transports), the
    openapi/list/missing-resource contracts over the union of Home and
    Member routes (`internal/app`); `actors.test.ts`.
  - Recorded limitations: a system admin who is not a project member is
    shown by id to non-admin viewers; the in-process key is made per
    transport (one per router build), not once per process; at S6c the
    Home still chose buffered vs stream by path (one stream since S6d).
- **S6d One relay (decision 1).** Files:
  `internal/pipeline/run/handler.go` (mounted by the Member router),
  `internal/memberclient` (run DTOs and methods deleted, `routing.go`
  retry deleted), `internal/projectclient` (buffered types deleted,
  mutation middleware), `internal/membertunnel` (`remote.go`,
  `dispatch.go`, `protocol.go`), `internal/app/serve.go`
  (the buffered branch of `relayProject` deleted). Checks: the S6c tests, artifact download
  and log SSE through both transports, idempotency replay and conflict
  tests on the Member router.
  Status: done. As built:
  - `run.Handler` is registered by `registerMemberProjectRoutes` and reads
    the Member's run and step repositories, `statsstore.Store` and the
    artifact store directly; it starts work through the run lifecycle
    (`run.HandlerDeps` `Submit`, `Sweep`, `Cancel`, `Rerun`, `RetryStep`,
    closures over `runlifecycle.Manager`). `run.ErrNotFound` replaces
    `memberclient.ErrRunNotFound`. The embedder hooks (`RunHooks`) run on
    the Member router. The log SSE stream writes and flushes its own loop
    (`gin.Context.Stream` needs `http.CloseNotifier`, which the tunnel's
    writer lacks). `POST /runs` and `POST /experiments` require `yaml`.
  - The Home registers no run route and imports no run handler; run paths
    reach the owner through `relayProject` like every other project path.
  - `relayProject` relays every project request over
    `ServeProjectHTTP`; a non-GET/HEAD request without an
    `Idempotency-Key` gets one. Deleted: `relayProjectBuffered`,
    `streamedProjectAPI`, `projectclient.Client` (`DoProjectRequest`),
    `Request`/`Response`, `projectclient.RoutingClient` (unused),
    `MethodProjectRequest`, the header allowlists, the typed run methods
    and their DTOs (`memberclient/dto.go`), their dispatch entries and
    wrapper DTOs, `remote.go`'s run methods and its 512 KiB range
    emulation (`ServeArtifact`, `artifactRoute`, `contentRangeTotal`),
    `InProcess.ServeArtifact`, the 6-second `SubmitRun` reconnect retry,
    and the run-domain error codes of the RPC error envelope.
  - `memberclient.Client` is `CreateProject` and `DeleteProject`;
    `membertunnel.Transport` is that plus `projectclient.StreamClient`, and
    `Endpoint` / `NewClient` / `NewInProcess` take a `StreamClient`.
  - Idempotency is `projectclient.RecordMutations`, middleware on the
    Member project router's JSON API role groups, after the role check
    (`project.NewRoleRoutes`), detached from the caller's connection (replay, 409 on a changed
    request, 409 while in progress; the response echoes the key). Uploads,
    MCP, `/events` and the browser proxies are registered outside those groups.
    The record is the only idempotency record: it holds an operation id,
    kept when a stale claim is reclaimed, from which every run the request
    starts takes its id (`runlifecycle` `startOnce`), so a reclaimed request
    that runs again starts only the runs the first attempt did not.
  - Checks: `TestProjectAPIRelaysToTheOwnerOverBothTransports` (replay,
    conflict, artifact download), `TestHomeRelayFailsClosedForANewMemberRoute`
    (also `Range` and 206 through both transports),
    `TestRunLogStreamThroughTheHome` (both transports),
    `TestMemberRouterRecordsMutationsByIdempotencyKey`,
    `TestHomeRelaysEveryProjectRequestOverTheStream`,
    `TestOwnerBoundsRelayedJSONBodies`, `TestRunArtifactsRequireTheProjectsRun`,
    `TestRunLogCursorPaginationHasNoGapsOrDuplicates`
    (`internal/app`); the rewritten `internal/pipeline/run` handler tests.
  - Recorded limitations: artifact download ignores `Range` (the store
    serves whole objects, `storage.ServeHTTP`); the relay passes `Range`
    through, so a handler that honors it gets it. A relay answer for an
    unreachable Member is 503 with `{"error": …}` and no `code`, for the
    run domain too.
- **S6e Planes as packages; control-plane-only Home.** Files: new
  `internal/controlplane`, `internal/execplane`; `internal/app` as the
  bundling root; `cmd/piper/config/{validate,server_secrets}.go`;
  `cmd/piper/commands/{server,config}.go`; member-scoped system routes
  and the UI Member selector (`frontend/src/features/{storage,system,credentials}`);
  `scripts/check-plane-imports.sh`; `Makefile`. Checks: plane lint,
  config tests, `TestE2E_ControlPlaneOnlyHomeWithMember`, UI e2e for the
  system pages, empty-directory UI state.

  Status: done. Step 6 is complete. As built:
  - Packages. `internal/controlplane` is the control plane's composition
    root: `Config` (auth, middleware, `server.http_addr`, the control
    database, the MCP Origin/Host allowlists), `App` over
    `controlstore.Repos` and `federation.Service`, `EnsureDefaultProject`,
    and `Handler(extra, Routing)` / `Serve` (auth and users, the
    directory and membership, federation, the Member-scoped system relay,
    UI, `/health`, the process `/metrics`, and the `NoRoute` project
    relay). `Routing{HomeID, Local, Remote, Owner}` is how it reaches
    owners; `DefaultOwner(hasLocal, remote)` is the default resolver.
    `internal/execplane` is the execution plane's composition root:
    runtime, queue, managers, access, the execution store, the Member
    project and system routers, the workload listener, `CreateProject` /
    `DeleteProject`, and the unexported `member` reached only through a
    `membertunnel.Endpoint` (`App.InProcess(homeID)` for the Local Member,
    `App.RunMemberTunnel` for a remote one). `internal/app` is the
    bundling root: `app.New` (a Home: the control plane, plus the
    execution plane and its in-process transport when `runtime.type` is
    set) and `app.NewMember` (the execution plane only). The root package
    `piper` delegates to it; `piper.NewMember` replaces the execution-only
    flag and the `Auth: Trusted` Member stub.
  - Shared listener plumbing (`internal/httpx/server.go`: body limits,
    TLS config, request metrics, `/health`, `MetricsAuth`,
    `ListenAndServe`) and the session cookie names (`internal/security`) moved
    out of the planes so neither imports the other's packages for them.
  - Store split: `internal/store` is plane-neutral (`DBConfig`, `Conn`,
    `Open(cfg, plane)`, migrations); `internal/store/controlstore`
    (directory, federation, and the auth repositories under
    `controlstore/{sqlite,postgres}`) and `internal/store/execstore`
    (every execution repository, `DeleteRun(s)`) each open one plane.
  - Plane lint: `scripts/check-plane-imports.sh` (in `make lint`) lists
    the non-test dependencies of each plane with `go list -deps` and fails
    when `internal/controlplane` reaches an execution-plane package
    (`internal/execplane`, `queue`, `access`, `runlifecycle`,
    `store/execstore`, `internal/storage`, `internal/notebook`, `internal/serving`,
    `internal/viewer`, `internal/template`, `internal/schedule`, `internal/pipeline/run`) or
    `internal/execplane` reaches a control-plane one
    (`internal/controlplane`, `store/controlstore`, `internal/auth`,
    `internal/federation`). Tests may cross: execplane route tests build a real
    `controlplane` Home in front of the execution plane.
  - Config (`cmd/piper/config`): `runtime.type` empty in home mode is a
    control-plane-only Home. It requires `home.tunnel_addr` and at least
    one `home.members` entry and rejects `ExecutionPlaneKeys`; member mode
    rejects `ControlPlaneKeys`. A key counts as set when it differs from
    the loader default. Beyond the §4 list, the execution keys include
    `server.allow_insecure_dev_key` and `server.db.execution`, and the
    control keys `server.db.control` (each plane's own database and
    credential-key switch). `EnsureServerSecrets` generates only the
    running planes' keys (control: `auth_signing_key` unless trusted,
    `metrics_token`; execution: `secret_encryption_key` unless the dev
    key, `workload_key`, `metrics_token`). `mcp.enabled` was removed: every
    execution plane serves MCP, and `mcp.allowed_origins` is optional
    ([mcp-access-tokens](mcp-access-tokens.md)).
  - Startup: `runHomeMode` lists `member-local` in the federation
    directory only with a Local Member and passes
    `piper.DefaultProjectOwner(hasLocal, remote)`. Without a Local Member
    the default project is not seeded, an empty `owner_member_id` answers
    400 "owner_member_id is required: this Home has no Local Member", and
    `member-local` is not a valid owner.
  - Member-scoped system routes: the Home mounts
    `/api/system/federation/members/{m}/*rest` behind `requireSystemAdmin`
    and relays it to Member `m` as `/system/{rest}` with a system
    delegation (empty `ProjectID`, role admin). A Member the Home does
    not know (not its Local Member, not an enabled directory entry)
    answers 404; a known one that is not connected answers 503. The
    Member serves its system router (`GET /system/settings`,
    `GET /system/storage/settings`, `POST /system/storage/settings/test`,
    `/system/credentials…`) only to a delegation with an empty
    `ProjectID` and role admin (otherwise 403), and a system delegation
    reaches nothing else. `/api/system/settings`,
    `/api/system/storage/settings*` and `/api/system/credentials*` are
    deleted; openapi has the Member-scoped paths with a `MemberID`
    parameter.
  - UI: `features/federation` has `memberSystemPath`,
    `resolveMemberChoices` / `useMemberChoices` (enabled Members; the
    Local Member when the directory is unavailable on an embedded Home;
    default `member-local` when it exists, else the first Member) and
    `MemberSelect`, also used by the project create form. The Storage
    page's Configuration tab has a Member selector (`?member=`) and reads
    that Member's storage settings and system credentials. Project pages
    that need the runtime (`DeployForm`, `LogViewer`, notebook create, the
    pipeline editor) read the owning Member's settings
    (`useProjectSystemSettings`). The root route shows "No Projects Yet"
    with a create link to whoever may create projects when the directory
    is empty, and the project switcher says "No projects yet".
  - Checks: `TestMemberSystemRoutesRelayToTheNamedMember` (in-process and
    tunnel), `TestMemberSystemRoutesUnknownAndOfflineMembers`,
    `TestMemberSystemRoutesRequireSystemAdmin`,
    `TestMemberSystemRouterAcceptsOnlySystemDelegations`
    (`internal/execplane`); `TestNewEnsuresDefaultProject`,
    `TestControlPlaneOnlyHome`, `TestNewMember`,
    `TestWorkloadListenerServesOnlyWorkloadRoutes`,
    `TestE2E_ControlPlaneOnlyHomeWithMember` (e2e: a runtime-less Home and
    a baremetal Member over the real tunnel; create, run, Member system
    settings, create without owner → 400), the postgres planes
    integration test (`internal/app`);
    `TestConfigRejectsIncompleteAuthCapabilities`,
    `TestAuthFactoryRunsDuringNew`, `TestDefaultOwner`
    (`internal/controlplane`); `TestValidateControlPlaneOnlyHome`,
    `TestValidateMemberRejectsControlPlaneKeys`,
    `TestEnsureServerSecretsPerPlane` (`cmd/piper/config`);
    `members.test.ts`, `e2e/member-system-pages.spec.ts`.
  - Recorded limitations: with an empty `mcp.allowed_origins` the Home
    rejects every MCP request that carries an Origin, so browsers cannot
    reach the endpoint, while non-browser clients can; the system settings the project pages read
    stay system-admin only, as before, so a non-admin sees runtime-specific
    defaults fall back as they did; `internal/project` still depends on
    `internal/statsstore` (shared, plane-neutral); the default project of a
    Home with a Local Member is seeded over an in-process transport bound
    to `project.LocalHomeID`, not to `home.id`, which only matters for the
    delegation's home field of that one call; a configured Member that
    never connected is listed and selectable in the UI and answers 503.

Each slice folds its lasting rules into the nodes and leaves listed in
[Tree nodes changed](#tree-nodes-changed) in the same PR.

## Decisions

Taken by the user, 2026-12-06, all as recommended in the sections above.

1. **One relay for project APIs** (§1): the run domain moves to the Member
   router; the typed run RPC and the buffered relay are deleted (S6d).
2. **Physical database** (§2): one database per plane (two SQLite files;
   a Postgres DSN per plane, which may be the same database).
3. **Workload listener key** (§3): `runtime.workload_addr` for every
   execution plane; Members drop `server.http_addr`.
4. **Member-scoped system routes now** (§7): settings, storage settings and
   system credentials go behind the relay in S6e, with a Member selector.
5. **Events and the MCP edge** (§7): project-scoped events through the
   relay replace the global `/events`; the MCP Origin/Host check moves to
   the Home.
