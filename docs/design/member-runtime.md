# A Member's runtime, part of what the Home knows of a connected Member

> Status: Implemented

## Problem

The New Project page asks for an **Owner Member** and shows an id and a connection state:
`member-kubeflow (connected)`. The Member decides where everything in the project runs, for
good, and its runtime decides what the user has to write: an image and a namespace on
Kubernetes, neither on bare metal. The page does not say which runtime a Member has. In the
role-based checks of 2026-12-28 new users stumbled here twice; after the first one the
preselected Member was removed, which made them choose but gave them nothing to choose by. An
id can carry the runtime in its name, but only if whoever installed the Member thought of it.

The Home manages what it knows of each Member, connected or not and since when, in the
connection its tunnel server keeps (`membertunnel.Server.Connection`), and the UI shows that. The
runtime is missing there because a Member never says it: its enrollment has its id and what
proves it.

How others do it: the place that runs the work says what it is when it registers, and the control
plane keeps and shows it. A
[Nomad client](https://developer.hashicorp.com/nomad/docs/deploy/nomad-agent) reports its task
drivers to the servers at its first registration, and a
[Kubernetes node](https://kubernetes.io/docs/reference/node/node-status/) publishes its container
runtime in its status.

## Non-goals

- A name or a description for a Member, written by an operator. It would be a second place that
  can say something else than the Member does.
- Anything that depends on the runtime. It is a word on the screen; forms go on reading the
  settings of the project's owner.
- Moving a project to another Member ([federation.md](federation.md#project-identity)).

## Design

**The Member says it once, when it enrolls.** `MemberEnrollment` gets `runtime`, the Member's
`runtime.type`. `App.RunMemberTunnel` fills it in from the execution plane's own settings, so there
is nothing to configure. The keepalive does not carry it: a runtime changes only with a restart of
the Member, and a restart enrolls again.

**The Home keeps it with the connection.** The tunnel server stores it beside `connectedAt` when it
accepts the enrollment, and keeps it like `connectedAt` when the connection ends. `Connection` gets
`Runtime`: that of the current connection, or of the last one when disconnected, and empty for
`never_connected`. It is in memory only, as the rest of the connection. It cannot differ from the
Member's: both live as long as the connection does.

**The Local Member** does not enroll. Its connection is `LocalConnection()`, made where the Home
composes its routing; it takes the runtime there, from the same configuration.

**The members list answers it, and the UI shows it.** `GET /api/system/federation/members` gets
`runtime` beside `connection`. No page asks for more than it does today:

| | Now | Then |
|---|---|---|
| Picker of New Project and Backends | `member-kubeflow (connected)` | `member-kubeflow (Kubernetes, connected)` |
| | `gpu-server (disconnected)` | `gpu-server (Docker, disconnected)` |
| | `lab (never connected)` | `lab (never connected)` |
| Federation Members | | a column **Runtime**, and a row in the panel; `—` when never connected |

**One name per runtime.** `runtimeLabel` (`Bare metal`, `Docker`, `Kubernetes`) moves from the
pipeline editor to `features/system`, which has the settings type, and the editor imports it
from there.

## Tree nodes changed

- [federation](../architecture/components.md#federation): "Owns", the runtime state of a Member's
  connection is `connected_at`, `disconnected_at` and `runtime`; "Interfaces", the members carry
  `runtime`.
- [contract-member-tunnel](../architecture/components.md#contract-member-tunnel): the
  `MemberEnrollment` frame has ids, nonce and runtime.
- [federation.md](federation.md): the enrollment frame ([trust model](federation.md#trust-model)),
  [connection state](federation.md#connection-state) and the picker's text. Its
  [routing](federation.md#routing) table named `…/members/{m}/settings`, which `d90f8798`
  had removed; the entry is gone.
- [ui](../architecture/components.md#ui): nothing it owns changes, nor does a playbook.

## State: new or changed owners

One value more in a state that exists: the Member's connection, in the memory of the tunnel
server, its only writer. No table, column or configuration key. The runtime itself stays the
Member's `runtime.type`.

## Interfaces changed

- [contract-member-tunnel](../architecture/components.md#contract-member-tunnel): field `runtime` of
  `MemberEnrollment` in [`proto/member.proto`](../../proto/member.proto). Producer: the Member's
  tunnel client. Consumer: the Home's tunnel server. It is not part of the proof's transcript: the
  Home decides nothing by it, and under TLS, the default, nobody on the way can change it.
- [contract-rest](../architecture/components.md#contract-rest): `runtime` of `FederationMember` in
  [openapi.yaml](../reference/openapi.yaml): `baremetal`, `docker`, `k8s`, or empty when never
  connected.

## Interactions with existing features

- Project scoping, deletion, retention, storage: no.
- Status machines: the connection states and their writer stay as they are.
- Runtimes: the same on all three; the value is handed on, never compared.
- Recovery: after a restart of the Home a remote Member has no runtime until it enrolls again,
  within seconds, exactly as its connection state.
- Auth: the members list is for system admins, as is creating a project.
- Remote Member: yes, that is the case it is for.
- A Home without federation routes (an embedded server) has no members list; its only Member is
  shown without a runtime, as now.

## Conflicts with principles and ADRs

None. P4: the Member says its runtime and the Home's connection is the one place it is read from.
[ADR 0001](../decisions/0001-one-runtime-per-installation.md) is why one word is enough, and
[ADR 0008](../decisions/0008-no-pre-release-compatibility.md) why the frame can simply change.
`scripts/check-runtime-names.sh` allows runtime names in the frontend only in listed files; the file
that `runtimeLabel` moves to joins that list.

## Alternatives

- **The UI asks each connected Member for its settings**, through the relay that serves
  `…/backends`. It needs no change of the tunnel, but the page would put together what the Home
  already manages: a request per Member, a moment or a failure in which the runtime is missing,
  and an old value until the page is opened again.
- **In every keepalive.** The keepalive is gRPC's own ping and carries no data; a second heartbeat
  for a value that cannot change while connected would be one more mechanism.
- **In the configuration of the Home (`home.members`).** Written twice, and wrong when one side
  changes.
- **Stored in `federation_members`.** The table holds the configured Members only. A stored runtime
  could outlive the Member that said it.

## Test plan

- `internal/membertunnel` (`connection_test.go`): the runtime while connected, after the end of the
  connection, never connected, and another one after enrolling again with it; the Local Member's.
- `internal/federation` (`handler_test.go`): `runtime` in the members list for each state.
- `internal/app`: a Member started through `RunMemberTunnel` is listed with its configuration's
  runtime (`control_only_e2e_test.go`), and the Local Member's comes from its execution plane.
- `frontend` unit (`members.test.ts`): the label connected, disconnected and never connected.
- Playwright (`federation-members.spec.ts`): the column, the panel, and two Members of different
  runtimes in the picker of New Project.
- On the test cluster: New Project names Kubernetes for one Member and Bare metal for the other.

## Rollout notes

No migration and no configuration. The Home and its Members run the same build
([versioning](federation.md#versioning)), so they are upgraded together, as always.

The link from the UI to the [user guide](../guide/README.md) that was asked for with this is a
change inside the ui component and needs no design. It lands with it: an entry **User Guide** at the
foot of the sidebar, not in the user menu, which an installation without sign-in does not have.
