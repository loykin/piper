# Architecture — Start Here

> Read this when: you are the coordinator (main session), or you are
> deciding where a change belongs.

This is the root (L0) of the documentation tree. It links down and states
nothing that a lower level owns.

## Direction

Piper is one Go binary that drives one runtime in-process
([ADR 0001](../decisions/0001-one-runtime-per-installation.md),
[execution model](execution-model.md)). The principles P1–P6 and the target
structure are in the [overview](overview.md); its gaps (A1–A6, R1–R8) are
the planned work. Open decisions D1–D4 in
[overview §7](overview.md#7-open-decisions) are **not decided yet**; don't
build on either answer without the owner. Accepted decisions are indexed in
[decisions/](../decisions/README.md).

## Documentation tree

Each level refines its parent and never contradicts it; when they disagree,
the parent wins ([docs/README.md](../README.md) rule 1).

```text
L0  architecture/README.md (this file) + overview.md + execution-model.md
L1  components.md nodes                       L2 leaves (playbooks)
    ├─ #api                                   backend/package-layout
    ├─ #projects-auth                         —
    ├─ #pipelines                             backend/pipelines
    │   ├─ #pipelines-lifecycle
    │   ├─ #pipelines-queue
    │   ├─ #pipelines-scheduler
    │   ├─ #pipelines-templates
    │   └─ #pipelines-agent                   (ADR 0003)
    ├─ #notebooks                             backend/notebooks (ADR 0004)
    ├─ #serving                               backend/serving
    ├─ #viewers                               —
    ├─ #storage                               backend/storage (ADR 0005)
    ├─ #logs-metrics                          —
    ├─ #retention-deletion                    backend/deletion (ADR 0002)
    ├─ #alerting, #integrations, #federation  —
    ├─ #store                                 (shares backend/deletion)
    ├─ #ui                                    frontend/README, data-and-api, routing,
    │                                         ui-and-styling, resource-pages, forms, polling
    ├─ #verification                          backend/testing, frontend/testing,
    │                                         qa/adversarial-qa
    ├─ #contract-manifest                     backend/manifests
    ├─ #contract-step                         (backend/pipelines#step-contract, ADR 0003)
    ├─ #contract-store                        (backend/storage#…, ADR 0005)
    ├─ #contract-rest                         backend/api-conventions, reference/openapi.yaml
    ├─ #contract-db                           —
    ├─ #contract-runtime-driver               backend/runtime-drivers (ADR 0001)
    ├─ #contract-mcp                          (ADR 0004)
    └─ #contract-events                       —
Process   playbooks/workflow.md (child of this file)
Changes   design/ docs: change requests against L1/L2, not a parallel branch
```

Who reads what:

- **The coordinator (main / architect agent)** works at L0–L1 and with design
  docs: this file, [components](components.md), the [overview](overview.md),
  the [ADRs](../decisions/README.md) and the [design docs](../design/README.md).
  It does not need to load every playbook.
- **Implementers** read the L1 node and the L2 leaves their brief names
  ([implementer brief](../playbooks/workflow.md#implementer-brief)). They do
  not need the whole architecture set.

## System map

One line each; detail, owned state and code paths are in
[components.md](components.md).

- [api](components.md#api): composes the server, routes, `/store`, `/events`, `/mcp`.
- [projects-auth](components.md#projects-auth): projects, roles, users, credentials.
- [pipelines](components.md#pipelines): run lifecycle, queue and dispatch,
  scheduler, templates and snapshots, the in-workload agent.
- [notebooks](components.md#notebooks): servers, volumes, history, MCP executions.
- [serving](components.md#serving): model services and their history.
- [viewers](components.md#viewers): TensorBoard/HTML viewers over artifacts.
- [storage](components.md#storage): one artifact store, built-in `/store`.
- [logs-metrics](components.md#logs-metrics): step logs and metrics backends.
- [retention-deletion](components.md#retention-deletion): TTL jobs, project-delete finalizer.
- [alerting](components.md#alerting), [integrations](components.md#integrations)
  (MLflow), [federation](components.md#federation) (experimental).
- [store](components.md#store): DB repositories and migrations.
- [ui](components.md#ui): the embedded React app.

Contracts between them: [components.md#contracts](components.md#contracts).
State written by more than one place today:
[components.md#shared-writers-known](components.md#shared-writers-known).
What every feature checks:
[components.md#cross-cutting-concerns](components.md#cross-cutting-concerns).

## How work flows

1. **Place it.** Find the L1 nodes the change touches in
   [components.md](components.md).
2. **Design gate.** If [design/README.md](../design/README.md#when-a-design-doc-is-required)
   says a design doc is required, the coordinator writes or reviews it
   against components.md, the principles and the ADRs.
3. **Brief.** The coordinator briefs implementers with the node and leaves
   to follow ([workflow](../playbooks/workflow.md)).
4. **Verify.** The coordinator reviews the diff and runs the checks
   ([workflow](../playbooks/workflow.md#before-signing-off),
   [adversarial QA](../playbooks/qa/adversarial-qa.md)).
5. **Fold back.** If ownership or a contract changed, components.md (and the
   leaves) change in the same PR.
