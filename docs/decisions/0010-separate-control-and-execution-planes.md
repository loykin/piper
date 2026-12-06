# 0010. Separate the control plane from the execution plane structurally

- Status: Accepted
- Date: 2026-12-06

## Context

[ADR 0006](0006-federate-installations-for-several-runtimes.md) has one Home
relay each project to the installation (Member) that owns it. Every Home
also has an in-process Local Member. Today that Local Member is not
separate from the Home. They share one `*app.App`, one database row per
project (`projects` is both the Home's directory entry and the Member's
execution anchor), one router and one listener. The Home serves local
projects with its own handlers instead of crossing the Member boundary.

Every such shortcut is a path that remote Members do not take, so bugs
appear on one side only. In trusted mode a docker or k8s workload can read
other projects through `/api`, because `/store` and `/api` share the
listener its `runtime.workload_url` points at. A remote Member never
expires viewers, because that work starts in the Home's `Serve`. The
Member's own project row is created lazily on some calls and not others.
Evidence is in
[design/control-execution-split.md](../design/control-execution-split.md#problem).

## Decision

1. Piper has two planes. The **control plane** (Home role) owns users,
   login, roles and membership, the project directory, the UI, `/api`, and
   routing to a project's owner. The **execution plane** (Member role)
   owns workloads, project data and the workload routes `/store`,
   `/metrics` and `/health`.
2. The control plane reaches the execution plane only through the Member
   boundary (`memberclient` lifecycle calls and the project relay). The
   Local Member is reached through an in-process transport that signs and
   verifies every call exactly like the tunnel. Local and remote differ
   only in transport.
3. The planes share no table and no row, and no foreign key crosses them.
   The directory entry and the Member's project row are different tables,
   each with one writer.
4. The execution plane serves workloads only on its own listener, also
   inside the Home process. `runtime.workload_url` points at that listener.
5. A Home with no Local Member (control plane only, remote Members only)
   is a supported configuration. The default deployment still runs both
   planes in one process.
6. Package structure and a lint enforce the separation: control-plane code
   does not import execution-plane packages, and the reverse.

## Alternatives considered

- **Keep the split logical and guard the shortcuts.** Rejected: guards
  around a wrong structure (P5), and each new local-only path brings back
  the same class of bug.
- **Always run the planes as separate processes.** Rejected: a
  single-node install would need two processes and a tunnel for no gain.
  Bundling in one process stays the default.
- **Reach the Local Member over a loopback gRPC tunnel.** Rejected: full
  framing cost for local traffic, with no difference in the code the
  Member runs.

## Consequences

- ADR 0006 is refined, not superseded: the Home and Members stay; the Local
  Member becomes a Member in every respect except transport.
- ADR 0001 is unchanged: each execution plane drives one runtime. ADR 0007
  is unchanged: every execution plane serves its own `/store`.
- A new overview §8 step (before federation trust and transport) carries
  the work. The shared-writer row for `projects` disappears. The federation
  gaps G8, G9 and the credential part of G10 close with it, while
  enrollment hardening (G6) and bounded queues (G7) stay in the following
  step.
- Rules land in components.md (api, projects-auth, federation, store and
  the member contracts) and in the storage, runtime-drivers, deletion,
  testing and package-layout playbooks.
