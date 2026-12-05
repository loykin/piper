# 0006. Several runtimes are operated by federating installations

- Status: Accepted
- Date: 2026-12-05

## Context

[ADR 0001](0001-one-runtime-per-installation.md) made each installation
drive exactly one runtime in-process and removed the worker tunnel. Its
consequence is that running more than one runtime (a Kubernetes cluster, a
GPU host with Docker, a bare-metal box) means running more than one
installation. Users still need to see and operate those installations from
one place: one login, one project list, one set of roles.

Home/Member federation was introduced together with ADR 0001
(2026-08-12..14) for that purpose: one installation (the Home) holds users,
sessions, the project directory and membership, and relays project requests
to the installation (the Member) that owns the project's execution state.
The architecture overview had proposed removing it as unfinished
complexity. Removing it would leave ADR 0001 without an answer for operating
several runtimes.

## Decision

Keep federation. Several runtimes are operated by federating
installations: one Home, any number of Members, each Member driving its own
single runtime as ADR 0001 requires. A project is owned by exactly one
installation, and every project-scoped request is executed there.

Federation is a first-class component, with its own design doc
([design/federation.md](../design/federation.md)) and its own contracts
([components.md#federation](../architecture/components.md#federation)).

## Alternatives considered

- **One installation with several runtimes.** Rejected: it reverts ADR 0001
  and brings back placement among dispatch candidates, the main source of
  the distributed-state bugs that ADR removed.
- **Separate installations with no shared UI.** Rejected: users would keep
  one login, one project list and one set of roles per runtime, and nothing
  would relate a project on one installation to the same team on another.

## Consequences

- Federation has a component node, contract nodes and a design doc. Its
  known gaps are listed in the design doc and scheduled in the
  [overview §8](../architecture/overview.md#8-order).
- Every change to project-scoped behavior must hold on a remote Member: the
  request is relayed, the workload runs on the Member's runtime against the
  Member's database and store. Designs answer the cross-cutting row
  "Works on a remote Member?"
  ([components.md](../architecture/components.md#cross-cutting-concerns)).
- ADR 0001 is unchanged: federation relays management requests between
  installations; it never dispatches workloads across them.
