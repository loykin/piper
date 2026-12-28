# Home/Member Federation

> Status: Partially implemented (one relay for every project request path,
> project lifecycle RPCs, zero-config TLS tunnel with a channel-bound
> enrollment proof that never sends the token, per-connection delegation
> keys and replay protection, flow-controlled streams, project delete on the
> owning Member, owner fixed at create; the open gaps are listed in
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
| **Home** | The control plane: the HTTP API and UI. `deployment.mode` empty or `home`. With `runtime.type` set it also runs a Local Member; without it it is a control-plane-only Home, whose projects all belong to remote Members (it then needs `home.tunnel_addr` and at least one `home.members` entry, starts with an empty directory, and a create must name its owner) | `home.id`, `home.tunnel_addr`, `home.members` (member id → enrollment token, e.g. from `piper member token`); `server.tls` (the tunnel's certificate when enabled; otherwise the Home generates one in `server.data_dir`); `home.allow_insecure_tunnel` (plaintext tunnel, for a TLS-terminating proxy) | `cmd/piper/commands/server.go` (home mode), `internal/controlplane`, `internal/app`, `internal/membertunnel/server.go` |
| **Local Member** | The Home's own runtime, in the Home's process, present when `runtime.type` is set (`member-local`). The Home reaches it only through the in-process Member transport (`membertunnel.InProcess`), which signs every call with a per-process random key and hands it to the same Member endpoint (`membertunnel.Endpoint`) a remote Member uses. Its workloads reach its own workload listener, which the Home process runs beside the control listener | `runtime.type`; `runtime.workload_addr` for the workload listener | `internal/execplane` (`member.go`, `InProcess`), bundled by `internal/app` |
| **Remote Member** | A separate installation with its own runtime, database and storage. `deployment.mode: member`. It serves no user API or UI; it dials the Home's gRPC tunnel outbound and reconnects every 5 s. Its only inbound HTTP is the [workload listener](#workloads-on-a-member) | `home.id`, `home.url` (`https`, or `http` for a Home with `home.allow_insecure_tunnel`), `home.enrollment_token`, `home.ca_file` (optional PEM bundle; when set the Home's certificate chain is verified as well; when unset it is not, and the channel-bound enrollment proof alone authenticates the Home), `deployment.member_id` (default: hostname-derived); `runtime.workload_addr` and `server.tls` for the workload listener (`server.http_addr` is rejected) | `cmd/piper/commands/server.go` (`runMemberMode`), `internal/membertunnel/client.go`, `internal/execplane` (`RunMemberTunnel`, `ServeWorkload`), `app.NewMember` |

Config validation: `cmd/piper/config/validate.go` (`validateDeployment`,
`validateControlPlaneOnlyHome`, `validateHomeFederation`). A single
installation is a Home with only its Local Member and no
`home.tunnel_addr`. A control-plane-only Home rejects the execution-plane
keys and a Member the control-plane keys (`ExecutionPlaneKeys`,
`ControlPlaneKeys`).

### Ownership: Home vs Member

| Owned by the Home | Owned by the Member that owns the project |
|---|---|
| Control database (`server.db.control`): users, sessions, login history; project directory (`project_directory`, incl. `owner_member_id`), membership and roles (`project_members` → `project_directory`); federation tables `federation_members` (the configured Members), `federation_audit_events`; each Member's [connection state](#connection-state), in memory only | Execution database (`server.db.execution`): its own `projects` rows (`id`, `created_at`); runs, steps, schedules, templates and snapshots, notebooks, services, viewers, alert rules, project credentials, MLflow links, logs and metrics, artifacts in its own store; `project_mutations` (idempotency records for relayed writes); its system settings, storage settings and system credentials (the reserved `system` project), managed from the Home through the Member-scoped system routes |

A Member executes a project's workloads on its own runtime against its own
database and store. The Home never reads a Member's repositories; it calls
the Member through `memberclient.Client` or `projectclient.Client`.

### Project identity

- A project has the same ID on the Home and on its owning Member.
  `project.ProjectRef{HomeID, MemberID, ProjectID}` (`internal/project/ref.go`)
  identifies it globally.
- The Home's `project_directory.owner_member_id` (default `member-local`)
  names the owner. It is chosen once, in `POST /projects` (`owner_member_id`;
  `federation.Service.CreateProject`), and never changes. Moving a project
  is delete plus create, with an explicit copy of what should move
  ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)).
- **Project create.** The Home's `BeforeCreate` hook calls
  `memberclient.Client.CreateProject` on the owner
  (`membertunnel.MethodCreateProject` for a remote one) before it writes
  the directory entry. The owner creates its own `projects` row
  (idempotent; an existing row keeps its `created_at`). An unreachable
  owner answers 503 and nothing is written on the Home. A relayed request
  for a project the Member has no row for answers 404
  (`requireExecutionProject`, `internal/execplane/member.go`); the
  Member never creates a row on its own.
- **Project delete.** The owner deletes everything it owns, including its
  own `projects` row; the Home deletes its directory entry. The Home's
  `BeforeDelete` hook calls only `memberclient.Client.DeleteProject` for the
  owner (`membertunnel.MethodDeleteProject` for a remote one), which runs
  `App.DeleteProject` there: stop live workloads, purge statistics, delete
  the `projects/<p>/` prefix and local directories, delete the row (its
  cascade removes the project-owned rows). An unreachable Member answers 503
  and the Home keeps its directory entry. Then the Home deletes its
  directory entry, a row of another table in another database
  ([deletion](../playbooks/backend/deletion.md#project-delete)).
- **One storage namespace per installation.** Each installation has its
  own `storage:` block ([ADR 0005](../decisions/0005-storage-configured-in-one-place.md)).
  A project's objects live only in its owning installation's store; no two
  installations share a store or read each other's keys.

### Trust model

1. **Transport.** The Home's tunnel listener serves TLS by default with
   no operator setup: with `server.tls.enabled` it uses that certificate;
   otherwise it generates a self-signed ECDSA P-256 certificate once and
   keeps it in `server.data_dir` (`.tunnel-tls.crt`, `.tunnel-tls.key`,
   key mode 0600; `membertunnel.LoadOrCreateCertificate`), reusing it on
   restart. Only `home.allow_insecure_tunnel: true` makes the listener
   plaintext (h2c), with a loud startup warning
   (`tunnelServerOptions`, `cmd/piper/commands/server.go`). A Member
   follows its `home.url` scheme (`clientDialOptions`,
   `internal/membertunnel/enroll.go`):
   - `https` with `home.ca_file`: TLS; the Home's chain and name are
     verified against that bundle **and** enrollment is channel-bound.
   - `https` without `home.ca_file`: TLS without chain verification
     (`InsecureSkipVerify`); the channel-bound enrollment proof (below) is
     the Home's authentication. This is the zero-config default.
   - `http`: plaintext, for a Home with `home.allow_insecure_tunnel`.
   A scheme that does not match the Home's listener fails at connect with
   a hint naming the setting (`Client.transportHint`); `home.ca_file` with
   an `http` `home.url` is rejected by config validation. Which of the two
   `https` modes applies is decided by `home.ca_file` alone; the system
   roots are never consulted implicitly.
2. **Enrollment: a mutual, channel-bound proof.** The token never crosses
   the wire. Four frames (`proto/member.proto`):
   1. Member → Home `MemberEnrollment{home_id, member_id, nonce_m, runtime}`.
      `runtime` is the Member's `runtime.type`, for the Home to show
      ([connection state](#connection-state)); it is not part of the proof.
   2. Home → Member `MemberEnrollmentChallenge{nonce_h, channel_binding}`.
      `channel_binding` is `TLS_EXPORTER` when the Home's own connection
      is TLS, `NONE` when its listener is plaintext. The Member follows
      it; the Home always verifies against its own connection, so a
      binding rewritten on the way only fails the enrollment.
   3. Member → Home `MemberEnrollmentProof{proof_m}`. The Home checks
      `home_id`, then compares `proof_m` with the proof it derives from
      `home.members[member_id]` in constant time (`hmac.Equal`); an
      unknown member id fails the same way (`PermissionDenied`).
   4. Home → Member `MemberEnrollmentAccepted{proof_h}`, the first frame
      after registration. A member id with a live connection is refused
      with `AlreadyExists` instead (never a takeover). The Member compares
      `proof_h` in constant time and serves no frame from the Home before
      it matches (`Client.enroll`).

   The Member proves first, so the Home reveals a proof only to a peer
   that has proven the token: anyone who can reach the tunnel port learns
   nothing that tests a token guess.
3. **Key derivation** (`enrollment.derive`). With `E` the RFC 9266
   `tls-exporter` channel binding of the TLS session (32 bytes,
   `ExportKeyingMaterial("EXPORTER-Channel-Binding", empty context)`;
   empty with binding `NONE`):

   ```
   th  = SHA-256(len‖"piper member enrollment v1" ‖ len‖home_id ‖ len‖member_id
                 ‖ len‖nonce_m ‖ len‖nonce_h ‖ len‖binding name ‖ len‖E)   (len = uint32 BE)
   prk = HKDF-Extract(SHA-256, salt = th, secret = token)
   proof_m        = HKDF-Expand(prk, "piper member enrollment v1 member proof", 32)
   proof_h        = HKDF-Expand(prk, "piper member enrollment v1 home proof", 32)
   delegation key = HKDF-Expand(prk, "piper member enrollment v1 delegation key", 32)
   ```

   The token is only the HKDF secret; it never keys an HMAC. Every
   connection has its own proofs and delegation key (fresh nonces, and over
   TLS its own exporter); the key dies with the connection, so a delegation
   signed for one connection does not verify on another. The Local
   Member's in-process transport keeps its own per-process random key.

   **Why a TLS-terminating man in the middle fails.** A party between a
   Member without `home.ca_file` and the Home can present its own
   certificate and open its own TLS session to the Home. It then holds two
   TLS sessions with different exporters `E1` (to the Member) and `E2` (to
   the Home). It cannot forge `proof_m` or `proof_h`: both are keyed by the
   token, which it never sees. It cannot relay them either: the Member's
   `proof_m` is bound to `E1` and the Home verifies against `E2`, so the
   Home refuses it; rewriting the challenge's binding to `NONE` gives a
   proof the Home, which verifies against `E2`, also refuses. Relaying
   yields only `proof_m`, which is a function of the token: with a token
   of at least 32 random bytes an offline guess is hopeless, with a short
   one it is not, hence the startup warning below. Verified by
   `TestChannelBindingRejectsATLSTerminatingRelay`.

   **Plaintext** (`home.allow_insecure_tunnel`). There is no exporter, so
   the proofs bind only the ids and both nonces. The token is still never
   sent, but everything else on the tunnel (delegations, relayed requests
   and responses) is readable by an on-path observer, and an on-path
   attacker can relay the enrollment and then sit on the connection: it
   cannot sign a delegation (it lacks the key), so it cannot start a call
   of its own, but it can read and alter the unsigned bytes of the calls
   the Home makes (relayed request bodies and every response). Use it only behind a TLS-terminating proxy
   (an ingress) or on a trusted network. Behind a terminating proxy the
   Member's leg is TLS but not channel-bound (the Home sees no TLS, so it
   names binding `NONE`); set `home.ca_file` to the proxy's CA so the
   Member authenticates the proxy, otherwise the Member logs a warning
   that the proxy is unauthenticated. A LoadBalancer or NodePort Service,
   or an ingress in TLS passthrough mode (e.g. Traefik `IngressRouteTCP`
   with `passthrough: true`), keeps the Home's TLS end to end and works
   with the default.

   **Tokens.** `piper member token` prints 32 random bytes, base64url
   (43 characters). A configured token shorter than 32 bytes
   (`membertunnel.MinTokenBytes`, counted on the configured string) is
   accepted with a startup warning on the Home (per member) and on the
   Member (`enrollmentTokenWarnings`).
4. **Liveness.** Because a second enrollment is refused, the Home must
   drop a dead connection on its own: gRPC keepalive pings an idle
   connection every 15 s and drops it when a ping is not answered within
   10 s; the Member pings every 15 s too (the Home permits pings down to
   10 s). A Member that exits closes its connection and is dropped at once;
   one whose host vanished is dropped within about 25 s, and a restarted
   Member, which redials every 5 s, enrolls within about 30 s.
5. **Delegation per call.** The Home authenticates the user and resolves
   the project role, then signs every call: HMAC-SHA256 keyed with the
   transport's delegation key over home, member, project, actor, role,
   operation, payload hash, a random nonce (16 bytes), issued-at and
   expiry; lifetime 60 s (`internal/memberclient/auth.go`). The Member
   endpoint (`membertunnel.Endpoint`, for the tunnel and the in-process
   transport alike) verifies the signature and that the ref names this
   Home and this Member (`verifyCall`), then refuses a nonce it has already
   accepted: it keeps each accepted nonce until its delegation expires, so
   the set is bounded by the delegations accepted within one lifetime and
   is pruned by expiry. A captured delegation cannot be replayed.
6. **Authorization on the Member.** On relayed project routes the Member's
   router enforces each route's minimum role (`project.NewRoleRoutes`)
   against the role the Home signed; the run domain is one of these routes
   (`internal/execplane/member_project.go`). The Member has no user records and
   does not look up membership; the actor ID is carried for attribution.
7. **No user credentials cross to a Member.** The Member trusts the Home
   by the signed delegation, never by the user's session. The relay strips
   Piper's auth cookies and `Authorization` before the request reaches the
   Member, over the tunnel and in-process alike
   ([contract-workload-proxy](../architecture/components.md#contract-workload-proxy)).
8. **Baremetal Members.** Workloads run as the server's OS user
   ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)), so they
   can read the Member's config, including its enrollment token.

Choices and alternatives:

- *Mandatory, operator-provisioned TLS* (step 7): `home.tunnel_addr`
  required `server.tls`, a Member required `https` and verified the chain
  against the system roots or `home.ca_file`. Replaced: many operators
  cannot easily create a private certificate, and a TLS-terminating
  ingress in front of the Home was impossible. The generated certificate
  plus channel binding gives the same protection against a TLS-terminating
  attacker with no setup.
- *Verifying the chain against the system roots when `home.ca_file` is
  unset*: would make a Home with a public certificate fail closed on a
  mismatched name, but the same setting would then mean two things
  depending on the Home's certificate. Not added: `home.ca_file` alone
  selects chain verification (a public-CA Home can set `home.ca_file` to
  the system bundle). A separate opt-in switch is a possible addition.
- *Sending the token inside TLS* (step 7): a TLS-terminating party, now
  possible without chain verification, would learn it. Replaced by the
  proofs.
- *Home proves first*: the Member would never reveal a proof to an
  impostor Home, but every peer that reaches the Home's port could collect
  a Home proof and guess the token offline. The Home's port is the more
  exposed side, so the Member proves first.
- *A separate tunnel certificate setting* (`home.tunnel_tls`): not added;
  `server.tls` is the certificate of every listener of the process, and
  the generated certificate covers the unset case.
- *Mutual TLS with a client certificate per Member*: stronger identity,
  but needs a CA and certificate provisioning per Member; deferred with
  token rotation and revocation.
- *A static signing key derived from the token* (`HMAC(token, label)`):
  never changes, so a delegation would verify on every connection;
  per-connection derivation gives each connection a fresh key.
- *Take over the live connection*: lets anyone who holds a token silently
  hijack a working Member. Refusing it and bounding dead-connection
  detection with keepalive keeps the live Member in place and still lets a
  restarted one back in.
- *A shorter delegation lifetime instead of nonces*: narrows the replay
  window but does not close it.

Recorded limitations:

- The token is static per Member: no rotation or revocation (change it
  on both sides and restart). It no longer crosses the wire.
- A Member without `home.ca_file` authenticates the Home only by the
  token: whoever holds a Member's token can impersonate the Home to it.
- A short token can be guessed offline from one captured `proof_m`
  (warned at startup, not refused).
- With `home.allow_insecure_tunnel` there is no channel binding; see
  *Plaintext* above.
- The generated certificate is valid for 10 years and is not rotated; it
  matters only to a Member that pins it with `home.ca_file`.

### Stream flow control

Every project HTTP stream of a remote Member shares one gRPC stream and
one recv loop per side, so the recv loop must never block on one stream
(a slow consumer would stall every other stream and RPC on the
connection) and must not queue without bound (a slow consumer would grow
memory without bound). Each direction of each stream therefore has a
credit window of 1 MiB (`streamWindow`, `internal/membertunnel/framequeue.go`):

- The sender (`sendWindow`, used by `streamConn.Write`) sends data frames
  of at most 32 KiB only against credit, and waits for credit otherwise.
- The receiver (`httpFrameQueue`) queues frames without blocking the recv
  loop and returns credit (`MemberHTTPStreamData.window_update`, a frame
  with no data) after each data frame has been taken by the stream's
  consumer (`pumpFrames`: a pipe write returns once the reader has read
  it). Its queue therefore never holds more than the window; a frame
  beyond the window is a protocol violation that fails that stream only.
- A side that ends its stream (its End frame) consumes nothing more: the
  peer stops waiting for credit and discards what it still writes. So an
  owner that answers before reading the whole request (413 for an
  oversized body) is relayed at once instead of stalling the Home.
- A slow consumer (a browser that stops reading a download, a Member
  handler that writes an upload to a slow disk) stalls only its own
  stream's sender. Memory per side is bounded by 1 MiB per open stream.

Alternatives: a bounded queue whose push blocks the recv loop
(head-of-line blocks the connection); a bounded queue that drops or tears
down on overflow (corrupts any large upload or download); one gRPC stream
per HTTP request, which would use HTTP/2's own flow control but needs the
Home to open streams toward a Member that only dials out, a larger
protocol change. The window size trades throughput over latency (1 MiB per
round trip) against memory per stream.

### Routing

Home-side routing is in `internal/controlplane/router.go`. The Home router registers
only control-plane routes (the table's "Home only" row); every other
`/api/projects/{p}/…` and `/projects/{p}/…` path, the run domain included,
reaches gin's NoRoute handler `relayProject`, which authenticates, checks
the project role (viewer floor; the Member re-checks each route's role),
and relays to the owner — the Local Member over the in-process transport,
a remote Member over the tunnel. The MCP endpoint is the one project path
the Home routes explicitly (`ANY /api/projects/{p}/mcp`): it authenticates
an agent token or the session, authorizes, checks the MCP Origin/Host
policy and runs the same relay step (`relayToOwner`); the relay strips the
credential, so the Member never sees an agent token. A new Member route is
therefore served only by the owner, never by a Home handler. On the Member side
`membertunnel.Endpoint` verifies each call, then serves it through
`newMemberProjectRouter` (`internal/execplane/member_project.go`), or for project
create and delete through `memberclient.Client`
(`internal/execplane/member.go`). There is one relay transport, the
project HTTP stream; there is no typed run call.

| Path | Transport | Limits | Retry and idempotency |
|---|---|---|---|
| Every project API path: runs (submit, sweep, cancel, rerun, retry, logs and their SSE stream, metrics, artifact list and download), schedules, project credentials, alerting, serving, notebooks, notebook executions, MCP, viewers, MLflow, templates, uploads (`/uploads…`), project events (`/events`, SSE), notebook / serving / viewer browser proxies | Project HTTP stream, `relayProject` (MCP: its own route) → `ServeProjectHTTP` ([contract-member-project-relay](../architecture/components.md#contract-member-project-relay)); bodies, `Range`, downloads and SSE pass through unbuffered | The Home bounds a body only by the 4 GiB blob ceiling; the owner's router applies each route's limit (JSON 1 MiB, upload 4 GiB); 32 KiB data frames | Not retried by the Home; a broken stream fails the request. Non-GET requests get an `Idempotency-Key` (the caller's, or one the Home adds); the Member project router records it in `project_mutations` for its JSON API routes (`projectclient.RecordMutations`). Same key with a different request, or from another actor → 409; same key in progress → 409; completed → the stored response, a 5xx included, for 24 hours (a new attempt takes a new key). The route's role is checked before the record, so a refused request is neither recorded nor replayed. A claimed request finishes on the Member even when the client, the Home or the tunnel goes away. A stale claim runs again under its first operation id, which is the run id for `POST /runs`. The Home's own 503 (unreachable Member) and 502 (broken relay) are not recorded: a client that gets one retries with the same key. Uploads (write-once by name, 409 on a repeat), MCP, events and proxies are not recorded |
| Project create (`POST /api/projects`) | Typed RPC `CreateProject` to the owner, then the Home writes its directory entry | — | Not retried; an unreachable Member → 503 and nothing is written. The call is idempotent, so a repeated create adopts the Member's row |
| Project delete (`DELETE /api/projects/:id`) | Typed RPC `DeleteProject` to the owner ([contract-member-rpc](../architecture/components.md#contract-member-rpc)), then the Home deletes its directory row | — | Not retried; an unreachable Member → 503 and the delete aborts, so it can be repeated |
| Member system routes: `/api/system/federation/members/{m}/backends`, `…/credentials…` (system admins only) | Project HTTP stream to Member `m`'s system router (`/system/…`) with a system delegation (empty project id, role admin); the Member serves its system router only to such a delegation | As above | Not retried; a Member the Home does not know → 404, a known one that is not connected → 503 (the UI does not offer it; [connection state](#connection-state)) |
| Home only: project list/get, membership, auth and users, `/api/system/*` (`users`, `federation/members`, `federation/audit-events`) | not relayed | — | — |
| Workload routes `/store`, `/metrics`, `/health` (`App.WorkloadHandler`) | Not relayed: every execution plane serves its own on its workload listener (`runtime.workload_addr`, `server.tls`), the Home process's Local Member and a remote Member alike. The Home's control listener (`server.http_addr`) has no `/store`; it serves its own `/health` and a process-only `/metrics` | `/store` body ≤ 4 GiB | None |

**Fail-closed rule.** The Home mounts no Member handler: every project
route is registered only on the Member project router, and the Home
reaches it only through the relay step (`relayProject`, or the MCP route). A new project route therefore
cannot be served by the Home; a path the owner does not serve answers 404
there. An unreachable Member answers 503
(`memberclient.ErrMemberUnavailable`); other relay failures answer 502.

### Connection state

`GET /api/system/federation/members` answers each configured Member with
its connection state: `connection` (`connected`, `disconnected`,
`never_connected`), `connected_at` (when the current connection, or the
last one, was accepted) and `disconnected_at` (when the last connection
ended; set only while `disconnected`).

- **Owner**: the Home's tunnel server (`membertunnel.Server.Connection`),
  which registers a connection when it accepts an enrollment and records
  its end when the stream closes (a Member that exits, or one keepalive
  drops). The control plane reads it through its routing
  (`controlplane.Routing.Remote`, a `membertunnel.Remotes`) and joins it
  with the directory in the members handler.
- **Runtime.** The Member names its `runtime.type` when it enrolls; the
  server keeps it with the connection, also after it ends, so it is
  empty only while `never_connected`. A runtime changes only by a restart
  of the Member, which enrolls again. Nothing on the Home decides by it.
- **In memory, not stored.** `federation_members` keeps only the
  configured Members; `federation_audit_events` keeps the
  `member.connected` / `member.disconnected` history. After a Home restart
  every remote Member is `never_connected` until it enrolls again, which
  is the truth: the Home has not reached it since it started.
- **Local Member**: always `connected` (it runs in the Home's process; no
  `connected_at`). A Home without a tunnel listener reports every remote
  Member `never_connected`.
- **UI**: the Federation Members page shows the runtime and the state, polled every 10 s.
  The Member picker (`MemberSelect`: project create, Storage
  configuration with its system credentials) lists a Member that is not
  connected but disables it, defaults to the Local Member when connected,
  otherwise the only connected Member, and blocks the form when none is
  connected. Each entry says the runtime and the state (`Kubernetes, connected`).
  A page asked for a Member that is not connected
  (`?member=`) says so and does not call it. A Member can still drop
  between a poll and a call; that call answers 503 as above.

### Workloads on a Member

A Member's workloads run on its runtime and use its store. In member mode
`runMemberMode` serves, beside the tunnel, the workload listener
(`App.ServeWorkload`) on `runtime.workload_addr` with `server.tls`, the same
listener the Home process runs for its Local Member. It has only the three
workload routes (`App.WorkloadHandler`):

- `/store` (docker and k8s, any backend): the Member's own containers and
  pods reach the Member's own store at the Member's own
  `runtime.workload_url`, with project tokens from the Member's own
  `server.workload_key` and its own `projects` rows. Another project's
  token → 403, no token → 401. Raw store keys never reach a workload.
- `/metrics`: only the Member's `server.metrics_token`. No session is
  accepted on any listener.
- `/health`.

A Member has no control listener, so member mode rejects
`server.http_addr`. If either the tunnel client or the listener stops, the
other stops too. Checked by `TestE2E_HomeWithDockerMemberWorkloadListener`
(`internal/execplane/member_workload_e2e_test.go`).

### Events

`GET /api/projects/{p}/events` is relayed over the streaming relay to the
project's owner, whose project router (`GET /api/projects/{p}/events`) streams
that project's events from its own event bus as SSE. The tunnel flushes
each chunk, and the Member request ends when the Home request ends.
There is no installation-wide event stream.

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
| G10 | Members have no user records | Not scheduled; needs its own design | — |

Closed in step 7: G6, enrollment hardening (each connection derives its
own delegation key, a second enrollment for a live member id is refused
and keepalive drops a dead connection, and each delegation carries a
nonce the Member accepts once; the step-7 TLS-only transport and token in
the enrollment frame were later replaced by the zero-config TLS tunnel
and the channel-bound proof, see [Trust model](#trust-model)); G7, unbounded stream frame queues (each
stream direction is flow controlled by a credit window; see
[Stream flow control](#stream-flow-control)).

Closed in step 6 (S6c): G8, `/events` never showed remote projects; events
are now per project and relayed to the owner like every project route.
Closed in step 6 (S6d): G9, MCP over the buffered relay; MCP, like every
project request, now rides the one project HTTP stream.
Closed in step 6 (S6e): the credential part of G10; a Member's system
credentials, settings and storage settings are managed from the Home
through the Member-scoped system routes.

Closed in step 4 ([project isolation](project-isolation.md)): G1, artifact
download without a run→project check (S4c: required `projectID` on
repositories and run calls, A7); G2, remote project delete reaching only
the statistics (S4e: `DeleteProject` on the owner, see
[Project identity](#project-identity)); G3, owner change stranding data
(S4e: the owner is fixed at create and the operation is removed).

Closed in step 5: G4, a Member serving no HTTP and so no `/store`,
`/metrics` or `/health` (S5c: the Member workload listener, see
[Workloads on a Member](#workloads-on-a-member)).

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

No new stored state. Owners as listed in [Ownership](#ownership-home-vs-member)
and [components.md#federation](../architecture/components.md#federation);
each Member's connection state is runtime state of the tunnel server
([connection state](#connection-state)).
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
      Members serve their own `/store` (G4 closed).
- [x] Retention: each installation runs its own TTL jobs.
- [ ] Auth / roles: G10 (G6 closed).
- [x] Storage backend: any backend on a docker/k8s Member, through its
      own `/store` (G4 closed).
- [x] Remote Member: this document.

## Conflicts with principles and ADRs

- P5: G11.

## Alternatives

See [ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md).

## Test plan

Today: signing (`internal/memberclient/auth_test.go`,
`internal/membertunnel/auth_test.go`, including a delegation signed with the
enrollment token and a replayed delegation over both transports),
enrollment (`enroll_test.go`: proofs and key bound to every transcript
field, nonce pruning, zero-config TLS with the generated certificate, the
`home.ca_file` path, a TLS-terminating relay refused without the token on
the wire, a wrong token refused in both directions, a plaintext tunnel and
a plaintext Home behind a TLS-terminating proxy, a mismatched `home.url`
scheme failing with a hint, a second enrollment refused until keepalive
drops a vanished Member's connection and the restarted Member enrolls;
`certificate_test.go`: the generated certificate persists across restart), stream flow control (`remote_test.go`:
the window bound, and over a real tunnel a stalled download and a stalled
upload that stop their sender within one window while another stream and
an RPC still complete), dispatch table (`dispatch_test.go`), loopback
gRPC over TLS with a generated certificate (`tunnel_test.go`,
`internal/testutil.TLSCert`), token generation and short-token warnings
(`cmd/piper/commands/server_test.go`), relay stubs
(`internal/execplane/project_relay_test.go`), and a two-app baremetal end-to-end
test (`internal/execplane/membertunnel_e2e_test.go`, build tag `e2e`), which also
creates projects through `POST /api/projects` (the Member row exists
before the first request, which is `POST /runs`, with no manual seeding),
deletes a project owned by the remote Member and checks its rows, its
`projects` row, the Home's directory entry and its `projects/<p>/` objects
are gone, and that an unreachable owner answers 503 on create and delete.
The Member-scoped system routes are tested over both transports
(`internal/execplane/system_routes_test.go`), and a control-plane-only
Home with one remote Member end to end
(`TestE2E_ControlPlaneOnlyHomeWithMember`, `internal/app`, tag `e2e`,
which also follows the members API from `never_connected` through
`connected` to `disconnected` and a 503 once the Member stops).
Connection state: the tunnel server's transitions
(`internal/membertunnel/connection_test.go`), the members handler's join
and paging (`internal/federation/handler_test.go`), the Local, an enrolled
and an idle remote Member through the Home router
(`TestFederationMembersReportConnectionState`,
`internal/execplane/system_routes_test.go`), the picker's choices
(`frontend/src/features/federation/members.test.ts`) and the badge and
disabled options in the browser (`frontend/e2e/federation-members.spec.ts`).

Not covered today: the member binary, docker/k8s Members, real storage,
notebooks / serving / MCP over the tunnel, cross-project requests through the Home. The boundary e2e in overview §8 step 10 adds a Home+Member
topology with cross-project 404/403, delete and restart.

## Rollout notes

None; no compatibility with earlier builds
([ADR 0008](../decisions/0008-no-pre-release-compatibility.md)).
