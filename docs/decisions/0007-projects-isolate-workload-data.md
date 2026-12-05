# 0007. Projects isolate workload data

- Status: Accepted
- Date: 2026-12-05

## Context

Piper has per-project membership and roles: a user sees and changes only
the projects they belong to. The workload data path does not follow that
model. Run artifacts and snapshots are stored under keys with no project in
them, every docker/k8s workload receives one installation-wide token for
`/store`, and with an s3 backend the workload receives the raw access keys.
A step can therefore read and write another project's data (confirmed live;
[overview §4.1](../architecture/overview.md#41-add-a--missing-structure-each-is-a-confirmed-defect)).

## Decision

1. **Projects are the isolation boundary for workload data on docker and
   k8s.** Every storage key a workload can reach starts with
   `projects/<p>/`.
2. **A workload gets a project token**, `HMAC(server key, project)` (the server
   key is already per installation), delivered by file (docker) or Secret (k8s), never on argv.
   `/store` serves only keys under the token's project.
3. **Workloads reach storage only through `/store`**, also when the backend
   is s3. Raw storage credentials never leave the server. If large-artifact
   performance becomes a problem, it is changed inside `planAccess`, not by
   handing out credentials.
4. **Guarantee level.** A workload can reach only its own project's data.
   This is not hostile multi-tenant isolation: workloads share nodes and a
   kernel, there is no network policy, and the k8s namespace is not per
   project.
5. **Baremetal has no isolation.** Workloads run as the server's OS user.
   The docs and the startup log say so.
6. **Sharing across projects is an explicit copy.** Data moves from one
   project to another (and between Members, relayed by the Home) only as an
   explicit "send" into the target project's `projects/<p>/uploads/…`.
   There are no live cross-project reads. The copy is not built yet.

Owning the name also makes project delete one prefix delete.

## Alternatives considered

- **Projects as folders only.** Keep one installation-wide data path and
  treat projects as UI grouping. Rejected: it means dropping per-project
  roles, or keeping roles that the data path silently ignores.
- **Per-object ACLs, or signed expiring prefix-scoped tokens.** Rejected:
  more machinery (issuance, expiry, revocation, an ACL store) for the same
  guarantee a stateless per-project HMAC gives.

## Consequences

- Target structure and the steps that build it:
  [overview §2.1, §3.1, §3.3](../architecture/overview.md#3-processing-structure--who-goes-where)
  (A1, A2, A4) and [§8](../architecture/overview.md#8-order).
- `/store` and its token rules: [storage playbook](../playbooks/backend/storage.md#configuration-and-reachability)
  ([contract-store](../architecture/components.md#contract-store)).
- On a federated installation, a Member's workloads use that Member's own
  `/store` ([design/federation.md](../design/federation.md)).
- Multi-tenant hardening (network policy, per-project namespaces, separate
  nodes) is outside this decision; an installation that needs it runs
  separate installations.
