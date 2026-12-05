# Home/Member Federation

> Status: Partially implemented (relay of every project request path, typed
> run RPC, enrollment and signed delegation, project delete on the owning
> Member, owner fixed at create; the open gaps are listed in
> [Gaps against the target](#gaps-against-the-target))

Decision: [ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md),
the counterpart of [ADR 0001](../decisions/0001-one-runtime-per-installation.md).
Component and contracts: [components.md#federation](../architecture/components.md#federation),
[contract-member-rpc](../architecture/components.md#contract-member-rpc),
[contract-member-project-relay](../architecture/components.md#contract-member-project-relay),
[contract-member-tunnel](../architecture/components.md#contract-member-tunnel).

## Problem

ADR 0001 gives each installation exactly one runtime. Operating several
runtimes means operating several installations, and users need one login,
one project list and one set of roles across them. Federation provides
that: one Home serves users and relays each project's requests to the
installation that owns the project's execution state.

## Non-goals

- Dispatching a workload from one installation's runtime to another's
  (ADR 0001 stays: federation relays management requests only).
- Live reads of one project's data from another project or another Member.
  Sharing is an explicit copy into the target project
  ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)); not built.
- Mixed versions between Home and Members (see [Versioning](#versioning)).

## Design (today)

### Roles

| Role | What it is | Config | Code |
|---|---|---|---|
| **Home** | A full installation with the HTTP API and UI. `deployment.mode` empty or `home` | `home.id`, `home.tunnel_addr`, `home.members` (member id → enrollment token) | `cmd/piper/commands/server.go` (home mode), `internal/app/serve.go`, `internal/membertunnel/server.go` |
| **Local Member** | The Home's own runtime, called in-process. Every installation has one (`member-local`) | none | `internal/app/memberclient_local.go` |
| **Remote Member** | A separate installation with its own runtime, database and storage. `deployment.mode: member`. It opens no inbound HTTP; it dials the Home's gRPC tunnel outbound and reconnects every 5 s | `home.id`, `home.url`, `home.enrollment_token`, `deployment.member_id` (default: hostname-derived) | `cmd/piper/commands/server.go` (`runMemberMode`), `internal/membertunnel/client.go` |

Config validation: `cmd/piper/config/validate.go` (`validateDeployment`,
`validateHomeFederation`). A single installation is a Home with only its
Local Member and no `home.tunnel_addr`.

### Ownership: Home vs Member

| Owned by the Home | Owned by the Member that owns the project |
|---|---|
| Users, sessions, login history; project directory (`projects`, incl. `owner_member_id`), membership and roles; system credentials; federation tables `federation_members`, `federation_audit_events` | Runs, steps, schedules, templates and snapshots, notebooks, services, viewers, alert rules, project credentials, MLflow links, logs and metrics, artifacts in its own store; `project_mutations` (idempotency records for relayed writes) |

A Member executes a project's workloads on its own runtime against its own
database and store. The Home never reads a Member's repositories; it calls
the Member through `memberclient.Client` or `projectclient.Client`.

### Project identity

- A project has the same ID on the Home and on its owning Member.
  `project.ProjectRef{HomeID, MemberID, ProjectID}` (`pkg/project/ref.go`)
  identifies it globally.
- The Home's `projects.owner_member_id` (default `member-local`) names the
  owner. It is chosen once, in `POST /projects` (`owner_member_id`;
  `federation.Service.CreateProject`), and never changes. Moving a project
  is delete plus create, with an explicit copy of what should move
  ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)).
- The Member creates its own `projects` row on the first relayed request
  for that project (`ensureExecutionProject`, `internal/app/memberclient_local.go`).
- **Project delete.** The owner deletes everything it owns, including its
  own `projects` row; the Home deletes its directory entry. The Home's
  `BeforeDelete` hook calls only `memberclient.Client.DeleteProject` for the
  owner (`membertunnel.MethodDeleteProject` for a remote one), which runs
  `App.DeleteProject` there: stop live workloads, purge statistics, delete
  the `projects/<p>/` prefix and local directories, delete the row (its
  cascade removes the project-owned rows). An unreachable Member answers 503
  and the Home keeps its row. Then the Home deletes its row, a no-op for a
  `member-local` project whose owner already deleted it in the shared
  database ([deletion](../playbooks/backend/deletion.md#project-delete)).
- **One storage namespace per installation.** Each installation has its
  own `storage:` block ([ADR 0005](../decisions/0005-storage-configured-in-one-place.md)).
  A project's objects live only in its owning installation's store; no two
  installations share a store or read each other's keys.

### Trust model

1. **Enrollment.** The Member's first frame is `MemberEnrollment{home_id,
   member_id, token}`. The Home accepts it if `home_id` matches and the token
   equals `home.members[member_id]` (`internal/membertunnel/server.go`). A
   new enrollment for the same member ID replaces the active connection.
   Transport: the Member uses TLS when `home.url` is `https` (else
   plaintext); the Home's tunnel listener uses TLS when `server.tls.enabled`.
2. **Delegation per call.** The Home authenticates the user and resolves the
   project role, then signs every call: HMAC-SHA256 keyed with the member's
   enrollment token over home, member, project, actor, role, operation,
   payload hash, issued-at and expiry; lifetime 60 s
   (`internal/memberclient/auth.go`). The Member verifies the signature and
   that the ref names this Home and this Member (`verifyCall`,
   `internal/membertunnel/protocol.go`).
3. **Authorization on the Member.** On relayed project routes the Member's
   handlers enforce each route's minimum role (`project.RequireRole`)
   against the role the Home signed. Typed run RPCs rely on the Home's role
   check (`pkg/pipeline/run/handler.go`). The Member has no user records and
   does not look up membership; the actor ID is carried for attribution.
4. **No user credentials cross to a Member.** The Member trusts the Home
   by the signed delegation, never by the user's session. The buffered
   relay forwards only an allowlist of headers (`relayRemoteProject`), and
   the streaming relay strips Piper's auth cookies and `Authorization`
   before the request enters the tunnel
   ([contract-workload-proxy](../architecture/components.md#contract-workload-proxy)).
5. **Baremetal Members.** Workloads run as the server's OS user
   ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)), so they
   can read the Member's config, including its enrollment token.

### Routing

Home-side routing is in `internal/app/serve.go`; the Member side serves
everything through `newMemberProjectRouter` (`internal/app/member_project.go`)
or `memberclient.Client` (`internal/app/memberclient_local.go`).

| Path | Transport | Limits | Retry and idempotency |
|---|---|---|---|
| Run domain: runs, experiments, steps, logs, metrics, artifact list and download (`pkg/pipeline/run`) | Typed RPC, `memberclient.Client` ([contract-member-rpc](../architecture/components.md#contract-member-rpc)) | Artifact download is served as serial 512 KiB range requests over the buffered relay (`remote.go`) | `SubmitRun` carries an idempotency key and is retried for 6 s across reconnects (`memberclient/routing.go`). `SubmitSweep` and other calls are not retried |
| Member project API: schedules, project credentials, alerting, serving, notebooks, notebook executions, MCP, viewers, MLflow, templates | Buffered relay, `relayRemoteProject` → `DoProjectRequest` ([contract-member-project-relay](../architecture/components.md#contract-member-project-relay)) | Request body ≤ 1 MiB | Non-GET requests get an `Idempotency-Key`; the Member records it in `project_mutations`. Same key with a different body → 409; same key in progress → 409; completed → the stored response |
| Uploads (`/uploads…`), notebook / serving / viewer browser proxies | Streaming relay, `relayRemoteProjectHTTP` → `ServeProjectHTTP` | Upload ≤ 4 GiB; 32 KiB data frames | None; a broken stream fails the request |
| Project delete (`DELETE /api/projects/:id`) | Typed RPC `DeleteProject` to the owner ([contract-member-rpc](../architecture/components.md#contract-member-rpc)), then the Home deletes its directory row | — | Not retried; an unreachable Member → 503 and the delete aborts, so it can be repeated |
| Home only: project create/list/get, membership, auth and users, `/api/system/*` (system credentials, `federation/members`, `federation/audit-events`), `/events`, `/store`, `/metrics`, `/health` | not relayed | — | — |

**Fail-closed rule.** Every route registered by the Member-owned
composition root sits in a group whose middleware relays it when the
project's owner is a remote Member. A new project route therefore cannot
fall through to the Home's local handlers. An unreachable Member answers
503 (`memberclient.ErrMemberUnavailable`); other relay failures answer 502.

### Workloads on a Member

A Member's workloads run on its runtime and use its store. Today a Member
serves no HTTP, so a docker or k8s Member has no `/store` for its
workloads: it works only with an s3 backend, which hands raw keys to the
workload (G4).

### Events

`/events` streams the Home's in-process event bus only. Remote projects'
events never reach it (G8).

### Versioning

The enrollment carries no version, and RPC payloads are JSON DTOs from
`internal/memberclient`. **The Home and every Member must run the same
build.** There is no compatibility between builds
([ADR 0008](../decisions/0008-no-pre-release-compatibility.md)).

## Gaps against the target

Each gap is fixed by the [overview §8](../architecture/overview.md#8-order)
step named.

| ID | Gap (code evidence) | Fix | Step |
|---|---|---|---|
| G4 | A Member serves no HTTP, so it has no `/store`, `/metrics` or `/health` (`runMemberMode`) | A workload-only listener on Members: `/store` with the project token, `/metrics` with its own scrape token, `/health` | 5 |
| G6 | Enrollment: plaintext allowed; token compared with `!=`; a new enrollment silently takes over the active connection; no nonce, so a captured delegation replays within 60 s; the enrollment token is also the signing key | Require `https`; constant-time compare; separate signing key from enrollment secret; reject a second live connection instead of taking over; nonce or equivalent | 6 |
| G7 | Stream frame queues are unbounded (`internal/membertunnel/framequeue.go`), so a slow consumer grows Home memory | Bounded queues with backpressure per stream | 6 |
| G8 | `/events` never shows remote projects (`eventsHandler`, `serve.go`) | Member events reach the Home's `/events` for projects it owns | 6 |
| G9 | MCP goes over the buffered relay; streaming MCP responses over the tunnel are untested | MCP on the streaming relay | 6 |
| G10 | Members have no user records, and a remote Member's system credentials (e.g. its storage credential) cannot be managed from the Home | Not scheduled; needs its own design | — |

Closed in step 4 ([project isolation](project-isolation.md)): G1, artifact
download without a run→project check (S4c: required `projectID` on
repositories and run calls, A7); G2, remote project delete reaching only
the statistics (S4e: `DeleteProject` on the owner, see
[Project identity](#project-identity)); G3, owner change stranding data
(S4e: the owner is fixed at create and the operation is removed).

## Tree nodes changed

- [components.md#federation](../architecture/components.md#federation):
  first-class node (Does, Owns, Interfaces, Must not, Code, Leaves).
- New contract nodes: `contract-member-rpc`, `contract-member-project-relay`,
  `contract-member-tunnel`; `contract-workload-proxy` (also covers the
  streaming relay).
- New cross-cutting row "Works on a remote Member?".
- No playbook yet; rules land in a backend playbook when the first gap is
  fixed.

## State: new or changed owners

No new state. Owners as listed in [Ownership](#ownership-home-vs-member)
and [components.md#federation](../architecture/components.md#federation).
`projects` has several writers today (the project handler, the federation
service, and the Member's auto-create); see
[shared writers](../architecture/components.md#shared-writers-known).

## Interfaces changed

None in this document; the three contract nodes above describe today's
interfaces.

## Interactions with existing features

- [x] Project scoping: requests are routed by the project's owner, and
      every repository call takes the project id (G1 closed).
- [x] Deletion / cascade: project delete runs on the owner (G2, G3 closed).
- [x] Status machines: unchanged; each Member owns its own.
- [x] Runtimes: each Member drives one runtime (ADR 0001); docker/k8s
      Members need G4.
- [x] Retention: each installation runs its own TTL jobs.
- [ ] Auth / roles: G6, G10.
- [ ] Storage backend: built-in store on a docker/k8s Member needs G4.
- [x] Remote Member: this document.

## Conflicts with principles and ADRs

- P3 / ADR 0007: G4 (raw s3 keys to Member workloads).
- P5: G11.

## Alternatives

See [ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md).

## Test plan

Today: signing (`internal/memberclient/auth_test.go`,
`internal/membertunnel/auth_test.go`), dispatch table
(`dispatch_test.go`), loopback gRPC (`tunnel_test.go`), relay stubs
(`internal/app/project_relay_test.go`), and a two-app baremetal end-to-end
test (`internal/app/membertunnel_e2e_test.go`, build tag `e2e`), which also
deletes a project owned by the remote Member and checks its rows, its
`projects` row and its `projects/<p>/` objects are gone, and that an
unreachable owner answers 503.

Not covered today: the member binary, docker/k8s Members, real storage,
notebooks / serving / MCP / SSE over the tunnel, `/events` for remote
projects, TLS, cross-project requests through the Home. The boundary e2e in overview §8 step 9 adds a Home+Member
topology with cross-project 404/403, delete and restart.

## Rollout notes

None; no compatibility with earlier builds
([ADR 0008](../decisions/0008-no-pre-release-compatibility.md)).
