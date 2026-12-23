# Jupyter Execution + MCP Integration Design

> Status: Partially implemented (Phases 0–3 core; `internal/notebook/execution`,
> `internal/mcp`). This is the original design; where it and the code disagree,
> the code and the [notebooks playbook](../playbooks/backend/notebooks.md)
> win. Executions are created only through MCP
> ([ADR 0004](../decisions/0004-notebook-execution-is-mcp-only.md)); REST
> request bodies in §7.3 describe the shape passed to the service, not a
> REST create route.
>
> | Area | State |
> |---|---|
> | §5 KernelSession, execution state machine, storage policy | Implemented. The code also allows `cancelling → failed`; the `expire` leg of `awaiting_approval` is not implemented |
> | §6 execution semantics, idempotency | Implemented |
> | §7 REST (contents, kernel sessions, executions list/get/approve/deny/cancel) | Implemented, plus `GET/PUT /notebook-execution-policy` (per-project override) |
> | §8.1 transport | POST only; no GET/SSE. `initialize` negotiates between `2025-11-25` and `2025-06-18` ([mcp-access-tokens](mcp-access-tokens.md)) |
> | §8.2 tools | 9 of 12. Not implemented: `piper_start_notebook_server`, `piper_create_kernel_session`, `piper_close_kernel_session` |
> | §8.3 resources | Implemented |
> | §8.4 MCP Tasks | Not implemented (poll model) |
> | §9.1 RBAC | Implemented |
> | §9.2 auth | Stage 1, plus project-scoped, role-capped agent tokens accepted only on MCP ([mcp-access-tokens](mcp-access-tokens.md), [ADR 0011](../decisions/0011-agent-tokens-authenticate-only-mcp.md)). Stage 2 (OAuth, Protected Resource Metadata) not implemented |
> | §9.3 approval policy | `disabled`/`approval_required`/`allowed` and the project override are implemented. Not implemented: the guard that keeps `allowed` off baremetal without explicit operator configuration |
> | §11 limits, recovery, error codes | Implemented |
> | §12 federation | POST relayed; no SSE |
> | §13.1 events | Implemented |
> | §13.2 audit | Structured logs only; no audit table |
> | §13.3 metrics | Not implemented (no `piper_notebook_*` or `piper_mcp_*` collectors) |
> | §14.1 notebook detail | Link to executions only |
> | §14.2 execution history UI | Implemented |
> | §14.3 MCP connection guide and token management UI | Implemented as the AI Agents page's Access tab (endpoint, client snippets, agent tokens) |
> | §15 config | `mcp.enabled` removed (MCP is always served); `allowed_origins` (optional), `allowed_hosts` (not in this design), `session_ttl`, and `notebook_execution.*` except `enabled`. Not implemented: `mcp.public_url`, `mcp.auth_mode`, `mcp.protocol_versions`, `notebook_execution.enabled`, and the HTTPS/auth/baremetal-risk validations |
> | §18.2 v1 token | Decided: an agent token separate from user sessions ([ADR 0011](../decisions/0011-agent-tokens-authenticate-only-mcp.md)) |
> | Phase 4 (production auth) | Not implemented |
>
> Written: 2026-08-28
>
> Scope: extend Piper's existing Notebook feature so that, while people keep
> using it through the Jupyter UI, external AI clients can also use the same
> Notebook/Kernel safely through MCP.
>
> Related docs: [Backend playbooks](../playbooks/backend/README.md),
> [Frontend playbooks](../playbooks/frontend/README.md),
> [API conventions](../playbooks/backend/api-conventions.md),
> [Adversarial QA](../playbooks/qa/adversarial-qa.md),
> [ADR 0004](../decisions/0004-notebook-execution-is-mcp-only.md)

## 1. Summary

Piper already manages Jupyter server creation, start, stop, persistent volumes
and the browser proxy directly on `baremetal`, `docker` and `k8s`. What is
missing is **a control plane through which Piper manages Kernel/Cell/Notebook
execution inside Jupyter**, and an MCP interface that exposes that control
plane to external AI.

This design adopts the following structure.

```text
Person ── JupyterLab UI ── existing reverse proxy ─┐
                                                   │
Piper UI / REST API ───────────────────────────────┼─ NotebookExecutionService
                                                   │          │
External AI ── MCP Streamable HTTP ────────────────┘          │
                                                              ▼
                                                     NotebookGateway
                                                              │
                                               Jupyter REST + Kernel WebSocket
                                                              │
                                  existing Jupyter server on baremetal | docker | k8s
```

Key decisions:

1. The Jupyter UI and MCP do not replace each other. Users keep using
   JupyterLab as is; AI uses the same server and volume through Piper.
2. MCP tools do not drive Jupyter or the runtime directly. Both REST and MCP
   call `NotebookExecutionService`.
3. The existing `notebook.Manager` keeps ownership of the server/volume
   lifecycle. Kernel and Notebook execution are owned by a separate service so
   the two state machines are not mixed.
4. An MCP call that runs code is not held open as a long HTTP call. It creates
   an execution resource and returns `execution_id` immediately; status and
   cancellation are separate calls.
5. MCP 2025-11-25 Tasks is experimental, so v1 does not depend on it. Once it
   stabilizes, Piper execution resources can be mapped to Tasks.
6. Code run by AI always leaves a trace in a Notebook file or a result
   Notebook. Untraceable one-off `eval` is not offered in v1.
7. The Jupyter access token is an internal Piper secret. It is never returned
   by REST, MCP, logs or audit events.

## 2. Goals and non-goals

### 2.1 Goals

- Preserve the current experience of using JupyterLab directly in the browser.
- Let external AI find, read, execute Notebooks and fetch results within a
  project's scope.
- Keep execution results as `.ipynb` and execution history so a person can
  review them in Jupyter and continue working.
- Offer the same API and state model on all three runtimes.
- Make the requesting user, MCP client, target Notebook, code hash and result
  auditable.
- Avoid data corruption under concurrent edits, interrupts, restarts, server
  failures and Piper restarts.
- Keep project RBAC and Home/Member execution ownership.

### 2.2 Non-goals

- Reimplementing the JupyterLab UI in the Piper UI.
- Creating a new Kernel protocol or Notebook file format.
- Building a separate execution engine or job queue inside the MCP server.
- Embedding a natural-language-to-code model in the Piper server. Code
  generation is the MCP client's responsibility.
- Judging safety by inspecting Python source strings. Arbitrary code execution
  is controlled by runtime isolation, permissions, approval and resource
  limits, not by string filters.
- Collaborative editing or CRDTs in v1.
- Letting one Piper instance own several execution runtimes at once for the
  sake of MCP. The rule of one `runtime.type` per installation stays.

## 3. Current state and gaps

The current implementation already has these foundations:

- `internal/notebook/manager.go`: asynchronous lifecycle of Notebook servers and volumes
- `internal/notebook/driver.go`: server/volume driver boundary shared by the three runtimes
- `internal/notebook/handler.go`: project-scoped CRUD, start/stop, file listing and proxy
- `internal/notebook/workspace.go`: safe file-read boundary for local/K8s volumes
- `internal/notebook/dispatch/localdriver`: baremetal/docker execution
- `internal/notebook/dispatch/localdriver/k8s`: StatefulSet/PVC/Service execution
- `/projects/:project_id/notebooks/:name/proxy/*path`: Jupyter UI and WebSocket proxy
- Streamed project HTTP over the Member tunnel: the basis for forwarding HTTP, SSE and WebSocket

But the state Piper handles today stops at "is the Jupyter server running".
It does not manage:

- which Kernel session was created, and by whom
- which `.ipynb` was executed, and when
- which Cell is currently running
- whether execution cancel and Kernel interrupt succeeded
- where artifacts and Notebook outputs were stored
- whether code run by AI conflicted with edits a person made in Jupyter

### 3.1 Prerequisite security fix

`NotebookServer.Token` in `internal/notebook/model.go` is currently `json:"token"`,
so returning the stored object as a response can serialize the Jupyter token.
The OpenAPI `NotebookServer` schema has no token, but leaving it out of the
schema does not protect the actual response.

Before implementation, one of the following must be applied:

- Recommended: create an API-only `NotebookServerResponse` DTO and map only
  allowed fields.
- Minimum fix: change the stored model's token to `json:"-"` and assert its
  absence in every response test.

MCP is not enabled before this fix. `Endpoint`, `WorkDir` and `PID` also need
not be returned to external AI by default, so MCP results use a separate
public model instead of serializing the REST stored model.

## 4. Proposed architecture

### 4.1 Package boundary

```text
internal/notebook/
  manager.go                     existing server/volume lifecycle
  execution/
    model.go                     KernelSession, NotebookExecution
    repository.go                execution/session repository interface
    service.go                   domain logic and state transitions after authz
    scheduler.go                 per-notebook/kernel serialization and concurrency limits
    recovery.go                  recovery after a Piper restart
    handler.go                   project REST API
    gateway.go                   Jupyter control abstraction
    jupyter/
      client.go                  Contents/Sessions/Kernels REST
      channels.go                Kernel WebSocket message handling
      notebook.go                ipynb execution and output write-back
  mcp/
    server.go                    MCP protocol/transport setup
    tools.go                     tool input validation and service calls
    resources.go                 read-only resource templates
    public.go                    public DTOs and result size limits
```

Directory names may change during implementation, but this dependency
direction must hold:

```text
REST handler ─┐
              ├─> execution.Service ─> execution.Repository
MCP tools  ───┘              │
                             ├─> notebook.Repository / VolumeRepository
                             └─> NotebookGateway ─> Jupyter server
```

`execution.Service` does not import Gin or MCP types. MCP tools also do not
call the existing REST handlers through in-process HTTP.

### 4.2 NotebookGateway

To keep runtime differences out of the execution service, use an interface
like this:

```go
type NotebookGateway interface {
    ListContents(ctx context.Context, server *notebook.NotebookServer, path string) ([]ContentEntry, error)
    ReadNotebook(ctx context.Context, server *notebook.NotebookServer, path string) (*Document, error)
    SaveNotebook(ctx context.Context, server *notebook.NotebookServer, path string, doc *Document) error

    CreateKernelSession(ctx context.Context, server *notebook.NotebookServer, req CreateSessionRequest) (*KernelSessionInfo, error)
    GetKernelSession(ctx context.Context, server *notebook.NotebookServer, id string) (*KernelSessionInfo, error)
    DeleteKernelSession(ctx context.Context, server *notebook.NotebookServer, id string) error
    InterruptKernel(ctx context.Context, server *notebook.NotebookServer, kernelID string) error
    RestartKernel(ctx context.Context, server *notebook.NotebookServer, kernelID string) error

    Execute(ctx context.Context, server *notebook.NotebookServer, session KernelSessionInfo, req ExecuteRequest, sink OutputSink) error
}
```

On every runtime, the default implementation combines the existing
`NotebookServer.Endpoint`, the base URL configured in Jupyter
(`/projects/{project_id}/notebooks/{name}/proxy/`) and the internal token to
connect to the Jupyter Server REST API and the Kernel channels WebSocket.
Appending `/api/...` to `Endpoint` alone skips Jupyter's base URL and returns
404, so a single shared URL builder is used by both REST and WebSocket. The
Piper server must already reach that endpoint to serve the Jupyter browser
proxy, so no new worker or tunnel is needed.

The Jupyter token is passed only to `NotebookGateway`. Use the `Authorization`
header where possible so the URL query does not end up in logs, and do not
include the endpoint query or token in errors.

The Jupyter process currently starts with `allow_origin=*`, assuming the
browser proxy. Introducing MCP does not expose the Jupyter Service/host port
directly; external Origin checks happen at Piper's proxy/MCP boundary. Whether
Jupyter's own origin setting can be narrowed is verified as a separate
hardening item.

### 4.3 Execution service and Notebook server lifecycle

- An execution can be created only when the target
  `NotebookServer.Status == running`.
- When the server moves to `stopping`, `stopped` or `failed`, in-flight
  executions end as `failed(server_unavailable)`, or `cancelled` on an
  explicit stop.
- An MCP execution request does not implicitly create a Notebook server.
- A convenience `start_notebook_server` tool may call the existing
  `notebook.Manager.Restart`, but start and execute are separate calls. The
  client checks for running before executing.
- Deleting a Notebook server with active executions returns `409 Conflict`.
  Forced deletion is not in v1; executions must be cancelled first.

## 5. Domain model and state machine

### 5.1 KernelSession

To avoid confusion with the MCP protocol session, the API and code always use
the name `kernel_session`.

```go
type KernelSession struct {
    ID             string
    ProjectID      string
    NotebookName   string
    NotebookPath   string
    JupyterSessionID string // need not be exposed in API responses
    KernelID       string   // need not be exposed in API responses
    KernelName     string
    Status         string   // starting | idle | busy | restarting | closed | failed
    CreatedBy      string
    ClientID       string
    LastActivityAt time.Time
    CreatedAt      time.Time
    ClosedAt       *time.Time
}
```

- Piper IDs and Jupyter IDs are separate. External callers use only the Piper ID.
- Only one execute request is sent to a Kernel at a time.
- After the idle TTL, the Kernel is shut down and its status becomes `closed`.
- Sessions a user created in the Jupyter UI are not managed in v1. Piper owns
  and closes only the sessions it created.

### 5.2 NotebookExecution

```go
type NotebookExecution struct {
    ID              string
    ProjectID       string
    NotebookName    string
    NotebookPath    string
    ResultPath      string
    KernelSessionID string
    Kind            string // notebook | cell
    Status          string
    RequestedBy     string
    ClientID        string
    IdempotencyKey  string
    SourceSHA256    string // of the code to run: the ordered cell sources
    EditMode        string // append | replace for a cell, empty for a notebook
    CellIndex       int    // the cell a cell execution runs
    BaseContentHash string
    CurrentCell     int
    TotalCells      int
    ErrorCode       string
    ErrorMessage    string
    QueuedAt        time.Time
    StartedAt       *time.Time
    FinishedAt      *time.Time
    UpdatedAt       time.Time
}
```

State transitions:

```text
awaiting_approval ── approve ─┐
                             ▼
queued ──> running ──> succeeded
  │          │  │  └─> conflicted
  │          │  ├────> failed
  │          │  ├────> timed_out
  │          │  └────> cancelling ──> cancelled
  │          └────────> cancelled
  └───────────────────> cancelled

awaiting_approval ── deny/expire ──> cancelled
```

Terminal states are `succeeded`, `conflicted`, `failed`, `timed_out` and
`cancelled`. `conflicted` means the code finished running but the result could
not be safely written back to an original Notebook that a person modified. In
that case `ResultPath` must hold a recoverable result Notebook.

### 5.3 Storage policy

- Execution metadata and status are stored in SQLite/Postgres.
- Source code and full rich output are not copied into the DB.
- Notebook execution results are written back to the target `.ipynb`.
- Even when the target conflicted or the execution failed midway, a recovery
  copy is left at `.piper/executions/{execution_id}/result.ipynb`.
- For `cell` executions, the input code is also added to the target Notebook
  as a new cell, or replaces the given `cell_id`, before running. The DB audit
  record stores its SHA-256 instead of the source. `source_sha256` covers the
  code of either kind, as a hash of the ordered code-cell sources.
- The code is not in the DB. While an execution awaits approval,
  `GET /notebook-executions/{id}/code` reads it from the document that would
  run, on the notebook server.
- There is no per-cell output summary in the DB. An earlier draft had an
  `OutputSummary` field (a capped per-cell status JSON). Nothing ever wrote it,
  and the executed result Notebook at `ResultPath` already carries every
  cell's outputs and errors, so a second summary would have been the same
  concept stored twice. It was removed (column, API field and UI).
- Binary/HTML/image outputs are not put whole into MCP responses; a Notebook
  or file resource URI is returned instead.

DB migrations are added in the same order for SQLite and Postgres, and the
repository conformance suite covers both backends.

## 6. Execution semantics

### 6.1 Whole-Notebook execution

1. Validate project permission, server state, path and extension.
2. Check for duplicate requests using `Idempotency-Key`.
3. Read the original Notebook and compute its canonical content SHA-256.
4. Store the execution record as `queued` or `awaiting_approval`.
5. The scheduler acquires a Notebook/Kernel concurrency slot.
6. Create a Kernel session, or check the requested Piper kernel session.
7. Read the code to run and compare it with `source_sha256`. If it differs
   from what was requested (and shown for approval), nothing runs and the
   execution ends as `conflicted` / `content_conflict`. Then run code cells in
   document order; a cell execution runs the one cell it staged.
8. Convert each cell's `stream`, `display_data`, `execute_result` and `error`
   messages into ipynb outputs and update progress.
9. Apply both the per-cell timeout and the overall execution timeout.
10. Save the result recovery copy to a unique `ResultPath` first.
11. Write the result back to the target Notebook only if the original content
    hash has not changed.
12. Move the status and summary to a terminal state and publish an event.

The Jupyter UI does not know about Piper's lock, so the hash check is not a
full distributed lock. Piper therefore never overwrites the original first and
always creates a unique result recovery copy. When a concurrent UI edit is
detected, preserving the original and ending as `conflicted` takes priority.

### 6.2 Cell execution

v1 cell execution allows only two traceable modes:

- `append`: append a code cell to the end of the Notebook and run it
- `replace`: replace the source of the given stable `cell_id` and run it

Replacing by cell index alone is not allowed, because the index's meaning
changes when a person inserts a cell. When the target Notebook does not exist,
a new Notebook is created only when `create_if_missing=true` and an `.ipynb`
path are both given.

### 6.3 Cancel and timeout

- Cancelling a queued/awaiting execution only changes its status, without
  touching the Kernel.
- Cancelling a running execution first calls Jupyter interrupt.
- If the Kernel does not become idle within the grace period, Piper restarts
  only Kernels it owns.
- Kernels created by other executions or by the Jupyter UI are not shut down
  during cancellation.
- A client closing its MCP/HTTP connection is not treated as a cancel. The
  cancel API/tool must be called.

## 7. REST API

All resources live under `/api/projects/{project_id}` as per existing
conventions. `docs/reference/openapi.yaml` is updated in the same change as the code.

### 7.1 Contents

| Method | Path | Minimum role | Description |
|---|---|---:|---|
| `GET` | `/notebooks/{name}/contents?path=` | viewer | Directory or file metadata |
| `GET` | `/notebooks/{name}/documents?path=x.ipynb` | viewer | Read a size-limited Notebook document |
| `PUT` | `/notebooks/{name}/documents?path=x.ipynb` | member | Create/replace a Notebook, `base_hash` conflict check |

Paths must pass `CleanWorkspacePath`, and the Notebook document API allows
only `.ipynb` by default. General file reads have a separate allowlist and
size limit.

### 7.2 Kernel sessions

| Method | Path | Minimum role | Result |
|---|---|---:|---|
| `POST` | `/notebooks/{name}/kernel-sessions` | member | `201 KernelSession` |
| `GET` | `/notebooks/{name}/kernel-sessions` | member | Sessions owned by the caller; all for admin |
| `GET` | `/notebooks/{name}/kernel-sessions/{id}` | member | Public session status |
| `POST` | `/notebooks/{name}/kernel-sessions/{id}/interrupt` | member | `204` |
| `POST` | `/notebooks/{name}/kernel-sessions/{id}/restart` | member | `204` |
| `DELETE` | `/notebooks/{name}/kernel-sessions/{id}` | member | `204` |

### 7.3 Executions

| Method | Path | Minimum role | Result |
|---|---|---:|---|
| `GET` | `/notebook-executions?notebook={name}&limit=&offset=` | viewer | Execution history + `X-Total-Count` |
| `GET` | `/notebook-executions/{id}` | viewer | Status/progress/summary |
| `GET` | `/notebook-executions/{id}/code` | viewer | The code an approval would run: the cell and its `edit_mode`, or the notebook's code cells; `409` when the execution is not awaiting approval or the document no longer has the requested code, `503` when the notebook server is not running |
| `POST` | `/notebook-executions/{id}/cancel` | owner/admin | `204` |
| `POST` | `/notebook-executions/{id}/approve` | admin | `204` |
| `POST` | `/notebook-executions/{id}/deny` | admin | `204` |

Creation happens only through MCP tools (2026-10-22 decision, see the header).
Below is the shape of the request the tools pass to `CreateExecution`.

Create request example:

```json
{
  "kind": "notebook",
  "path": "experiments/train.ipynb",
  "kernel_session_id": "optional-piper-session-id",
  "timeout_seconds": 1800
}
```

Cell request example:

```json
{
  "kind": "cell",
  "path": "experiments/ai-analysis.ipynb",
  "edit": {
    "mode": "append",
    "code": "df.describe()"
  },
  "create_if_missing": true,
  "timeout_seconds": 300
}
```

Every execution creation supports an `Idempotency-Key` of up to 128
characters. The same project, actor, target and key with the same payload
returns the existing execution; a different payload is `409 Conflict`.

## 8. MCP server design

### 8.1 Transport and endpoint

For remote AI clients, Piper offers MCP's Streamable HTTP transport.

```text
POST/GET /api/projects/{project_id}/mcp
```

The project ID is not taken as an MCP tool argument; it is fixed by the
endpoint path and the auth context. This prevents tool calls on one connection
from accidentally acting on another project, and reuses the existing project
routing/RBAC/federation boundary.

Implemented against MCP 2025-11-25, with these rules:

- One endpoint handles POST and optional GET/SSE.
- Validate `Origin` and `Host` against an allowlist to block DNS rebinding.
- Negotiate the protocol version once, at `initialize`; the session keeps it
  and every later request's `MCP-Protocol-Version` must equal it.
- If the server issues a session ID, bind it to the user, project and client
  ID with a TTL. Domain execution state is not kept in MCP session memory.
- Executions stay in the DB and keep running even when the HTTP connection or
  MCP session goes away.
- The legacy HTTP+SSE transport is not offered in v1.

Reference specs:
[MCP transports](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports),
[MCP authorization](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization),
[MCP tasks](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks).

The 2026-07 stateless MCP spec was a release candidate at the time of writing.
Re-check the stable spec when implementation starts; this design's domain
execution resources are separate from the transport session, so they survive
a move to stateless.

### 8.2 Tools

Tool names are short and show the Piper namespace.

| Tool | Role | Mutates | Returns |
|---|---:|---:|---|
| `piper_list_notebook_servers` | viewer | read | Public server status list |
| `piper_get_notebook_server` | viewer | read | Public server status |
| `piper_list_notebook_files` | viewer | read | Path/size/modified time |
| `piper_read_notebook` | viewer | read | Trimmed ipynb or resource URI |
| `piper_start_notebook_server` | member | mutate | Server status; execution is separate |
| `piper_create_kernel_session` | member | mutate | Piper kernel session ID |
| `piper_execute_notebook` | member | mutate/runs code | Execution ID |
| `piper_execute_cell` | member | mutate/runs code | Execution ID |
| `piper_get_execution` | viewer | read | Status/progress/result URI |
| `piper_list_executions` | viewer | read | Paged execution history |
| `piper_cancel_execution` | owner/admin | mutate | Final/cancelling status |
| `piper_close_kernel_session` | owner/admin | mutate | Close confirmation |

The initial release offers no tools for server deletion, volume purge or
package installation. If packages are needed, build the environment from an
isolated image/prepare spec, or let approved execution code do it within the
Kernel's permissions.

Each tool declares JSON Schema input/output and returns structured output.
Annotations follow these rules exactly:

- Read tools: `readOnlyHint=true`, `openWorldHint=false`
- Execute tools: `readOnlyHint=false`, `destructiveHint=true`,
  `idempotentHint=false`, `openWorldHint` matching the runtime network policy
- cancel/close: `destructiveHint=true`; `idempotentHint=true` only when
  repeat calls are guaranteed safe

Annotations are only client UI hints and do not replace Piper's server-side
permission/approval checks.

### 8.3 Resources

Large results and readable documents are offered as MCP resource templates.

```text
piper://projects/{project_id}/notebooks/{name}/documents/{path}
piper://projects/{project_id}/notebook-executions/{execution_id}
piper://projects/{project_id}/notebook-executions/{execution_id}/result
piper://projects/{project_id}/notebooks/{name}/files/{path}
```

- The project in the URI must match the current endpoint's project.
- Text files and Notebook JSON are returned inline up to the configured byte limit.
- Binary content such as images is subject to supported MIME types and size limits.
- Symlink/`..`/absolute path escapes are rejected with the same rules as `WorkspaceReader`.
- Resource responses also never include tokens, host paths or internal endpoints.

Prompts are not a core execution feature and are out of v1 scope.

### 8.4 MCP Tasks and Piper executions

MCP 2025-11-25 Tasks fits long-running work well but is experimental. In v1,
every execute tool returns `execution_id`, `status` and `poll_after_ms` as a
regular structured result. The client calls `piper_get_execution`.

When Tasks stabilizes, add `taskSupport` to the tools and map 1:1 as below.

```text
MCP task ID <── mapping ──> Piper NotebookExecution.ID
tasks/get                 -> execution.Service.Get
tasks/cancel              -> execution.Service.Cancel
tasks/result              -> execution summary + result resource link
```

Piper execution resources are also needed by UI/REST users who do not use
MCP, so Tasks does not replace them.

## 9. Authentication, authorization and approval

### 9.1 Project RBAC

| Action | viewer | member | admin |
|---|:---:|:---:|:---:|
| View servers/files/execution history | O | O | O |
| Create Kernels / close own Kernels |  | O | O |
| Execute Notebook/cell |  | O | O |
| Cancel own executions |  | O | O |
| Cancel others' executions/Kernels |  |  | O |
| Manage MCP policy and unattended execution rights |  |  | O |

Notebook outputs can contain raw data, so the product policy that a project
viewer can read Jupyter/Notebook content must be explicitly reconfirmed. If
narrower permissions are needed, a follow-up design adds a `notebook:read`
scope separate from project roles.

### 9.2 Authentication stages

Piper's current access JWT is for browser login and does not provide a
standard OAuth authorization server, Protected Resource Metadata or
audience-bound MCP tokens. Calling it "MCP OAuth support" as is would be wrong.

Support in stages:

1. **Development/internal v1:** use a Piper bearer token or a project-scoped
   access token stored hashed. Enforce HTTPS and short expiry, and never show
   the token again in the UI. Document that this mode is not MCP OAuth
   interoperable.
2. **Remote production:** expose the MCP endpoint as an OAuth 2.1 resource
   server. Support Protected Resource Metadata, authorization server
   discovery, PKCE-compatible client flows, the `resource` indicator and
   audience validation. Prefer integrating with an OIDC/OAuth provider over
   Piper implementing a full OAuth authorization server.
3. The MCP inbound token is never forwarded to Jupyter. Piper makes internal
   requests with the separate Jupyter token it holds; token passthrough is
   forbidden.

### 9.3 Execution approval policy

AI code execution is riskier than ordinary CRUD. Each project has a policy.

```yaml
notebook_execution:
  mcp_policy: approval_required # disabled | approval_required | allowed
```

- `disabled`: only MCP read tools are offered
- `approval_required`: the execution record is created as `awaiting_approval`
  and enters the queue only after an admin approves it in the UI/API
- `allowed`: members can execute immediately; suited to isolated automation projects

An approver sees the code: while the execution awaits approval, its detail
shows the code above Approve/Deny, complete and unredacted ([ADR 0012](../decisions/0012-definitions-are-returned-as-stored.md)), and Approve
stays disabled while it cannot be read. What was shown is what runs, because
the run checks the hash (§6.1 step 7).

The default is `approval_required`. On `baremetal`, host permissions and
file/network boundaries are weak, so `allowed` is not permitted without
explicit operator configuration.

## 10. Per-runtime security and resource limits

Code AI runs in a Kernel has the same permissions as the Jupyter server user.
A "forbidden function list" cannot make that safe.

### 10.1 Common

- Apply the Notebook manifest's CPU/memory/GPU limits as is.
- Set an overall execution timeout, cell timeout, maximum queued executions
  and maximum Kernels.
- Set an MCP result byte limit and a file read limit.
- Do not automatically inject secrets/tokens into environment variables or output.
- Whether outbound network is allowed is decided by runtime policy and
  reflected in tool metadata.
- Do not write source code into ordinary application logs.

### 10.2 baremetal

- Show in the UI and configuration the current limitation that the Jupyter
  process shares no strong isolation with the Piper host.
- The default MCP policy is `disabled` or `approval_required`.
- Enabling unattended execution requires an explicit risk-acceptance setting.
- Until an OS sandbox is added, it is not treated as a multi-tenant security boundary.

### 10.3 docker

- Verify the existing Notebook container's CPU/memory/device limits.
- Do not mount the Docker socket or the whole Piper data root.
- Make only the Notebook volume writable and drop unneeded capabilities.
- In production, restrict egress through separate network configuration.

### 10.4 k8s

- Stay within the existing namespace allowlist.
- Do not give the Notebook pod's service account unneeded Kubernetes API permissions.
- ResourceQuota/LimitRange/NetworkPolicy are recommended.
- Do not add new privileged sidecars or worker tunnels for Kernel execution.

## 11. Concurrency, recovery and error handling

### 11.1 Concurrency

Default limits:

```yaml
notebook_execution:
  max_running_per_notebook: 1
  max_kernels_per_notebook: 2
  max_queued_per_project: 20
  kernel_idle_ttl: 30m
  cell_timeout: 5m
  execution_timeout: 1h
  inline_output_bytes: 65536
  file_read_bytes: 1048576
```

- Executions on the same Kernel are always serialized.
- Executions writing results to the same Notebook path are also serialized.
- Different Notebook paths and different Kernels may run in parallel within
  the configured limits.
- Exceeding a limit is handled with `429 Too Many Requests` or a bounded
  queue, not an unbounded wait.

### 11.2 Piper restart

On startup, scan `queued`, `running` and `cancelling` executions.

- queued: re-queue if the policy and server state are still valid
- running: check whether the Jupyter session/kernel exists and the execution marker
- If the Kernel is idle and a result recovery copy exists, verify the result
  and mark it complete
- If progress cannot be proven, do not automatically re-run the same cell;
  mark it `failed(recovery_uncertain)`
- cancelling: retry the interrupt and converge to a terminal state

Running arbitrary code twice can cause external side effects, so Piper never
"re-runs when unsure". The user must explicitly re-run with a new
Idempotency-Key.

### 11.3 Error codes

External API/MCP results separate a stable code from a human-readable message.

- `notebook_not_running`
- `kernel_unavailable`
- `kernel_died`
- `execution_timeout`
- `execution_cancelled`
- `content_conflict`
- `path_invalid`
- `output_too_large`
- `approval_required`
- `approval_denied`
- `runtime_unavailable`
- `recovery_uncertain`
- `status_conflict` — answers an approval, denial, cancellation or request for
  the code that comes too late; an execution never ends with it

Jupyter internal responses, tokens and host paths are never included verbatim
in messages.

## 12. Federation

The actual owner of a Notebook execution is the Member that owns the project.
Home does not replicate execution state or connect to Kernels directly.

- `/api/projects/{project_id}/mcp` uses the same fail-closed routing as other
  project APIs.
- Home puts the authenticated actor ID/role in the delegation, and the Member
  re-verifies it.
- Streamable HTTP POST/GET/SSE uses the existing streamed project HTTP path.
- The Member issues the MCP session ID; Home forwards it as an opaque header.
- A connection close must not turn into a cancel on the Member.
- Large outputs are not repeatedly copied into tunnel frames; resource reads
  have a byte limit.
- QA each runtime type separately on its own independent Member. Do not judge
  execution success from Home's success responses alone; cross-check
  Member/Piper/Jupyter logs.

Implementation needs these regression tests:

- MCP initialize and tool calls pass Home→Member
- SSE flush and reconnect
- Rejection of an invalid project delegation
- Execution continues while the Member is disconnected and can be queried after reconnect
- A remote project does not fall through to Home's local notebook repository

## 13. Events, audit and observability

### 13.1 Events

Publish these events on the existing `internal/event.Bus`:

- `notebook.execution.queued`
- `notebook.execution.started`
- `notebook.execution.progress`
- `notebook.execution.succeeded`
- `notebook.execution.failed`
- `notebook.execution.cancelled`
- `notebook.execution.conflicted`
- `notebook.kernel.created`
- `notebook.kernel.closed`

Progress events are not published without bound for every cell; they are
coalesced or rate-limited to a minimum interval. Event payloads never include
source code or full output.

### 13.2 Audit fields

Record for each mutating operation:

- actor ID and project role
- MCP client ID or REST/UI source
- tool/action name
- project, notebook server, notebook path, execution ID
- source SHA-256
- approver and approval time
- start/end/cancel and result code
- remote IP, only when a trusted proxy chain is configured

Jupyter tokens, inbound bearer tokens, source code and full rich output are
not stored in the audit table.

### 13.3 Metrics and logs

Recommended metrics:

- `piper_notebook_executions_total{runtime,status,source}`
- `piper_notebook_execution_duration_seconds{runtime,status}`
- `piper_notebook_execution_queue_depth{project}`, limited or aggregated after
  reviewing project label cardinality
- `piper_notebook_kernels{runtime,status}`
- `piper_mcp_requests_total{method,status}`
- `piper_mcp_tool_calls_total{tool,status}`
- `piper_mcp_active_sessions`

Logs use `project_id`, `notebook`, `execution_id`, `actor_id` and `client_id`
as structured fields and exclude code/output/tokens.

## 14. UI changes

Do not replace JupyterLab; only add management and review.

### 14.1 Notebook detail

Add to the existing `NotebookDetailPanel`:

- Latest execution status and a link to the execution history route
- Keep "Open Jupyter" while running
- Number of running Piper kernels/sessions
- The MCP execution policy
- Internal endpoints, tokens and host work dirs are not shown to ordinary users

### 14.2 Execution history

Add Notebook execution history to the project routes.

- `DataBodyTemplate.Resource` + server-side pagination
- Search follows the existing pattern of targeting notebook/path/id on the current page
- Row click opens the detail panel through `SidePanelProvider`.
- Detail shows cell progress, requester, source, result path, error code and approval info.
- `awaiting_approval` shows the code, or why it cannot be read (notebook server
  stopped), and offers approve/deny actions to admins below it.
- Notebook content editing and code writing happen in JupyterLab; Piper does
  not build a separate code editor.

### 14.3 MCP connection guide

The project admin screen offers only:

- The project-bound MCP endpoint
- The current read/execute/approval policy
- Create/revoke auth connections
- Last-used time and client name

The token is shown only once right after creation; afterwards only its hash
is stored. Follow the frontend guide: a dedicated route for the create form, a
DataGrid for the connection list, and a SidePanel for details.

## 15. Configuration

Proposed configuration:

```yaml
mcp:
  enabled: false
  public_url: "https://piper.example.com"
  allowed_origins:
    - "https://trusted-ai-client.example.com"
  auth_mode: piper_token # piper_token | oauth_resource_server
  protocol_versions:
    - "2025-11-25"
  session_ttl: 30m

notebook_execution:
  enabled: false
  mcp_policy: approval_required
  max_running_per_notebook: 1
  max_kernels_per_notebook: 2
  max_queued_per_project: 20
  kernel_idle_ttl: 30m
  cell_timeout: 5m
  execution_timeout: 1h
  inline_output_bytes: 65536
  file_read_bytes: 1048576
```

Both features are disabled by default. A setup with only MCP read-only on and
execution off must be possible. Config validation rejects:

- `mcp.enabled=true` with no auth method, or an HTTP production public URL
- A public bind with an empty Origin allowlist
- Negative/zero timeouts and unrealistic output limits
- Unattended `mcp_policy=allowed` on baremetal without a separate risk acceptance
- Unsupported MCP protocol versions

## 16. Implementation phases

### Phase 0 — Security and contract cleanup

- Remove `NotebookServer.Token` serialization, with regression tests
- Decide how much of endpoint/work_dir/pid public DTOs expose
- Make OpenAPI's current Notebook responses match the actual JSON
- Settle the project's Notebook content viewer policy

### Phase 1 — Shared Jupyter execution core

- `NotebookGateway` and the Jupyter client
- KernelSession/NotebookExecution repositories and migrations for both DBs
- Async scheduler, timeout, interrupt, recovery
- REST API and OpenAPI
- Execution history/approval UI
- Verify on the three runtimes first, without MCP

### Phase 2 — MCP read-only

- Streamable HTTP initialize, tools/list, resources/list/read
- Project-bound routing, auth, Origin/Host validation
- list/get/read tools
- Home/Member streamed HTTP verification

### Phase 3 — MCP execution

- kernel/execute/get/cancel tools
- Approval workflow
- Idempotency and output/resource limits
- Audit/metrics
- Client interoperability tests

### Phase 4 — Production auth and stabilization

- OAuth resource server mode and Protected Resource Metadata
- audience/resource validation
- Token/client management UI
- Optional mapping if a stable MCP Tasks spec exists

Each phase must be deployable independently behind a feature flag.

## 17. Test and verification plan

### 17.1 Unit/contract tests

- ipynb parse/save and Jupyter message→output conversion
- stream/display/error/clear_output/display_id update handling
- Rejection of path traversal, symlink escape, oversized file/output
- token/endpoint/work_dir absent from public DTOs
- Every allowed/rejected transition of the state machine
- Idempotency replay and payload conflict
- Actor ownership/RBAC/approval
- cancel/timeout/restart escalation
- SQLite/Postgres repository conformance
- MCP JSON Schema and structured output
- Origin/Host/protocol version/auth rejection

### 17.2 Jupyter integration tests

- Session creation on a real Jupyter Server
- Sequential code cell execution and saving execution count/output
- stdout/stderr/error/rich image results
- Interruptible long-running cell
- Dead kernel and restart
- `conflicted` and recovery copy on concurrent Jupyter UI edits
- Recovery of queued/running/cancelling after a Piper restart

### 17.3 Per-runtime adversarial QA

Following `docs/playbooks/qa/adversarial-qa.md`, verify `baremetal`, `docker`
and `k8s` each on a real Piper instance configured separately.

On each runtime:

1. Create a Notebook through the real UI form
2. A person writes and runs cells in JupyterLab
3. Run a Notebook on the same volume through an MCP execution (REST creation was removed, ADR 0004)
4. Do read→execute→poll→result with an MCP client
5. Exercise timeout, cancel, server stop, concurrent edit and oversized output
6. Cross-check UI results, DB state, `.ipynb`, Piper logs and Jupyter/runtime logs
7. Verify execution/Kernel/volume state after a restart

K8s includes namespace allowlist, RBAC and NetworkPolicy/egress conditions;
Docker checks bind mounts and resource limits; baremetal checks the host
isolation warning and the approval default.

### 17.4 Exit criteria

- No regression in the Jupyter UI workflow.
- The same `.ipynb` is visible from both the UI and MCP, and execution results are preserved.
- Executions can be queried by ID after the MCP connection closes.
- Duplicate requests and Piper restarts never silently re-run a cell.
- Concurrent user edits are never overwritten; a recovery copy is left.
- The Jupyter token is exposed nowhere in REST/MCP/logs.
- viewer/member/admin boundaries and the approval policy are enforced on the server.
- Real verification of the three runtimes and the federated Home→Member path is done.

## 18. Open decisions

Settle these before implementation starts:

1. Whether project viewers may read Notebook bodies and outputs, or a
   separate permission is required
2. Whether the development/internal v1 token is a project access token
   separate from existing user sessions
3. Which IdP to use in OAuth production mode, and how to map it to a Piper
   user `(issuer, subject)`
4. Retention TTL for result Notebooks, and handling of audit metadata on volume purge
5. Whether approving `approval_required` is limited to admins, or a separate
   approver permission exists
6. Whether v1 includes `replace cell`, or starts with the safer append-only

The default recommendation is to **first make the product decision on viewer
read access, then start with project access tokens, admin approval and
append-only cell execution**. OAuth and replace-cell are extended after the
core execution and MCP read-only are stable.
