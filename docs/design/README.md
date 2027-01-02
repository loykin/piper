# Design Docs

> Read this when: designing a feature or a change that adds state, crosses
> components, or changes a contract.
> Parent: [architecture/README.md](../architecture/README.md)

A design doc is a **change request against the documentation tree**, not a
parallel branch of it. It names the [components.md](../architecture/components.md)
nodes (L1) and playbooks (L2) it changes and proposes how. When the change is
implemented, its lasting content (ownership, contracts, rules) is merged into
those nodes and leaves in the same PR, and the design doc keeps only its
status and rationale. A design doc is therefore never the source of truth for
how the system works today; the tree is ([docs/README.md](../README.md) rule 1).

## When a design doc is required

Required when the change does any of these:

- adds state (a table, column, storage key prefix, runtime object or config key);
- crosses components (two or more L1 nodes change behavior);
- changes a contract ([components.md#contracts](../architecture/components.md#contracts));
- changes who writes an existing piece of state.

Not needed for a change contained in one component that follows its existing
playbooks (a bug fix, a new field rendered in the UI, a refactor inside one
package). The [workflow](../playbooks/workflow.md#design-before-implementation)
says who writes and reviews it.

## Template

Copy into `docs/design/<feature>.md`. Keep each section short; link instead
of restating rules.

```markdown
# <Feature>

> Status: Proposed | Partially implemented (<what>) | Implemented | Superseded by <doc or ADR>

## Problem
What is wrong or missing, with evidence (code path, user report).

## Non-goals
What this deliberately does not do.

## Design
How it works end to end.

## Tree nodes changed
- L1 nodes (components.md anchors) and what changes in each.
- L2 leaves (playbooks) and the rules added, changed or removed.

## State: new or changed owners
For each new or changed piece of state: its single owner (component), its
parent and name (overview §2.1), and who else may read it. No second writer;
if one exists today, say how this avoids making it worse
(components.md#shared-writers-known).

## Interfaces changed
Which contract (components.md#contracts), producer and consumer, and the
link to where the new contract will be defined.

## Interactions with existing features
Answer each one: yes / no / how.
- [ ] Project scoping: every row and key under one project; other project's id → 404
- [ ] Deletion / cascade: what removes it with its run / notebook / project
- [ ] Status machines: the single writer of each status it adds or moves
- [ ] Runtimes: baremetal, docker, k8s, and recovery after restart
- [ ] Retention: which TTL job bounds it
- [ ] Auth / roles: read role, write role, anything new handed to a workload
- [ ] Storage backend: built-in store, file://, s3://, from inside a container
- [ ] Remote Member: works when the project is owned by a remote Member

## Conflicts with principles and ADRs
Check overview P1–P6 and every ADR. Reversing an ADR needs a new ADR that
supersedes it, written before the code. Does this replace the wrong
structure at its owner and remove the old path in the same change
(overview P5)?

## Alternatives
What else was considered and why it lost.

## Test plan
Which checks prove it: unit and repository suites, route contract tests,
golden e2e per runtime, and the adversarial QA pass.

## Rollout notes
Migrations, config changes, and what an existing data_dir sees.
```

## Existing design docs

Except for agent-reads-logs-and-artifacts, agent-run-requests, agent-saved-templates, compare-outputs, data-retention, example-pipeline, experiment-comparison, experiment-page, federation, host-servers, list-queries, member-runtime, member-settings, metric-meaning, project-files, reuse-prepare, review-agent-executions,
role-aware-ui, run-metric-comparison, service-port, service-prepare, service-replacement, service-exposure-templates, service-notebook-logs, table-charts, tensorboard, user-accounts and workload-logs, these predate the change-request
rule and still carry full design text. Their status lines say where the code and playbooks
win; merge their lasting content into the tree when they are next reworked.

| Doc | Status | Nodes |
|---|---|---|
| [agent-reads-logs-and-artifacts](agent-reads-logs-and-artifacts.md) | Implemented | [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [logs-metrics](../architecture/components.md#logs-metrics), [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [store](../architecture/components.md#store), [contract-mcp](../architecture/components.md#contract-mcp), [contract-rest](../architecture/components.md#contract-rest), [contract-db](../architecture/components.md#contract-db) |
| [agent-run-requests](agent-run-requests.md) | Implemented | [pipelines-requests](../architecture/components.md#pipelines-requests), [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [store](../architecture/components.md#store), [contract-mcp](../architecture/components.md#contract-mcp), [contract-rest](../architecture/components.md#contract-rest), [contract-db](../architecture/components.md#contract-db) |
| [control-execution-split](control-execution-split.md) | Accepted — implementation in progress | [api](../architecture/components.md#api), [projects-auth](../architecture/components.md#projects-auth), [federation](../architecture/components.md#federation), [store](../architecture/components.md#store), [retention-deletion](../architecture/components.md#retention-deletion), [notebooks](../architecture/components.md#notebooks), [contract-member-rpc](../architecture/components.md#contract-member-rpc), [contract-member-project-relay](../architecture/components.md#contract-member-project-relay), [contract-store](../architecture/components.md#contract-store), [contract-events](../architecture/components.md#contract-events), [contract-rest](../architecture/components.md#contract-rest) |
| [agent-saved-templates](agent-saved-templates.md) | Implemented | [pipelines-templates](../architecture/components.md#pipelines-templates), [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp), [contract-db](../architecture/components.md#contract-db) |
| [compare-outputs](compare-outputs.md) | Implemented | [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp) |
| [data-retention](data-retention.md) | Implemented | [retention-deletion](../architecture/components.md#retention-deletion), [store](../architecture/components.md#store), [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [logs-metrics](../architecture/components.md#logs-metrics), [projects-auth](../architecture/components.md#projects-auth), [federation](../architecture/components.md#federation), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp) |
| [example-pipeline](example-pipeline.md) | Implemented | [ui](../architecture/components.md#ui) |
| [experiment-comparison](experiment-comparison.md) | Implemented | [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [pipelines-templates](../architecture/components.md#pipelines-templates), [ui](../architecture/components.md#ui), [store](../architecture/components.md#store), [contract-rest](../architecture/components.md#contract-rest), [contract-db](../architecture/components.md#contract-db) |
| [experiment-page](experiment-page.md) | Implemented | [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts), [ui](../architecture/components.md#ui), [store](../architecture/components.md#store), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp) |
| [federation](federation.md) | Partially implemented | [federation](../architecture/components.md#federation), [contract-member-rpc](../architecture/components.md#contract-member-rpc), [contract-member-project-relay](../architecture/components.md#contract-member-project-relay), [contract-member-tunnel](../architecture/components.md#contract-member-tunnel) |
| [host-servers](host-servers.md) | Implemented | [notebooks](../architecture/components.md#notebooks), [serving](../architecture/components.md#serving), [ui](../architecture/components.md#ui), [contract-runtime-driver](../architecture/components.md#contract-runtime-driver), [contract-db](../architecture/components.md#contract-db), [contract-rest](../architecture/components.md#contract-rest) |
| [jupyter-mcp-execution](jupyter-mcp-execution.md) | Partially implemented | [notebooks](../architecture/components.md#notebooks), [contract-mcp](../architecture/components.md#contract-mcp) |
| [list-queries](list-queries.md) | Implemented | [store](../architecture/components.md#store), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp) |
| [log-metric-storage-backend](log-metric-storage-backend.md) | Implemented (metrics); its log half is superseded by workload-logs | [logs-metrics](../architecture/components.md#logs-metrics) |
| [mcp-access-tokens](mcp-access-tokens.md) | Implemented | [projects-auth](../architecture/components.md#projects-auth), [api](../architecture/components.md#api), [federation](../architecture/components.md#federation), [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [contract-mcp](../architecture/components.md#contract-mcp), [contract-rest](../architecture/components.md#contract-rest) |
| [member-runtime](member-runtime.md) | Implemented | [federation](../architecture/components.md#federation), [ui](../architecture/components.md#ui), [contract-member-tunnel](../architecture/components.md#contract-member-tunnel), [contract-rest](../architecture/components.md#contract-rest) |
| [member-settings](member-settings.md) | Implemented | [ui](../architecture/components.md#ui), [federation](../architecture/components.md#federation), [store](../architecture/components.md#store), [logs-metrics](../architecture/components.md#logs-metrics), [contract-rest](../architecture/components.md#contract-rest) |
| [metric-meaning](metric-meaning.md) | Implemented | [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts), [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [ui](../architecture/components.md#ui), [contract-manifest](../architecture/components.md#contract-manifest), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp), [contract-db](../architecture/components.md#contract-db) |
| [mlflow-tracking-adapter](mlflow-tracking-adapter.md) | Partially implemented | [integrations](../architecture/components.md#integrations) |
| [project-isolation](project-isolation.md) | Accepted — implementation in progress | [storage](../architecture/components.md#storage), [pipelines](../architecture/components.md#pipelines), [serving](../architecture/components.md#serving), [notebooks](../architecture/components.md#notebooks), viewers (removed), [retention-deletion](../architecture/components.md#retention-deletion), [federation](../architecture/components.md#federation), [contract-store](../architecture/components.md#contract-store), [contract-step](../architecture/components.md#contract-step), [contract-manifest](../architecture/components.md#contract-manifest), [contract-member-rpc](../architecture/components.md#contract-member-rpc) |
| [pipeline-execution-templates](pipeline-execution-templates.md) | Implemented | [pipelines-agent](../architecture/components.md#pipelines-agent), [contract-step](../architecture/components.md#contract-step) |
| [project-files](project-files.md) | Implemented | [storage](../architecture/components.md#storage), [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [pipelines-templates](../architecture/components.md#pipelines-templates), [retention-deletion](../architecture/components.md#retention-deletion), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest) |
| [retry-continues-the-run](retry-continues-the-run.md) | Implemented | [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [pipelines-queue](../architecture/components.md#pipelines-queue), [contract-rest](../architecture/components.md#contract-rest) |
| [reuse-prepare](reuse-prepare.md) | Implemented | [pipelines-agent](../architecture/components.md#pipelines-agent), [retention-deletion](../architecture/components.md#retention-deletion), [ui](../architecture/components.md#ui), [contract-step](../architecture/components.md#contract-step), [contract-manifest](../architecture/components.md#contract-manifest) |
| [review-agent-executions](review-agent-executions.md) | Implemented | [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest) |
| [role-aware-ui](role-aware-ui.md) | Implemented | [projects-auth](../architecture/components.md#projects-auth), viewers (removed), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest) |
| [run-metric-comparison](run-metric-comparison.md) | Implemented | [logs-metrics](../architecture/components.md#logs-metrics), [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest) |
| [service-port](service-port.md) | Implemented | [serving](../architecture/components.md#serving) |
| [service-prepare](service-prepare.md) | Implemented | [serving](../architecture/components.md#serving), [tensorboard](../architecture/components.md#tensorboard), [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [contract-manifest](../architecture/components.md#contract-manifest), [contract-runtime-driver](../architecture/components.md#contract-runtime-driver) |
| [service-replacement](service-replacement.md) | Partially implemented | [serving](../architecture/components.md#serving), [retention-deletion](../architecture/components.md#retention-deletion), [ui](../architecture/components.md#ui), [contract-runtime-driver](../architecture/components.md#contract-runtime-driver), [contract-manifest](../architecture/components.md#contract-manifest), [contract-rest](../architecture/components.md#contract-rest), [contract-db](../architecture/components.md#contract-db) |
| [service-exposure-templates](service-exposure-templates.md) | Implemented | [serving](../architecture/components.md#serving), [contract-manifest](../architecture/components.md#contract-manifest) |
| [service-notebook-logs](service-notebook-logs.md) | Superseded by workload-logs | [logs-metrics](../architecture/components.md#logs-metrics), [serving](../architecture/components.md#serving), [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest) |
| [table-charts](table-charts.md) | Implemented | [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle), [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest), [contract-mcp](../architecture/components.md#contract-mcp) |
| [tensorboard](tensorboard.md) | Implemented | [tensorboard](../architecture/components.md#tensorboard), [serving](../architecture/components.md#serving), [storage](../architecture/components.md#storage), [retention-deletion](../architecture/components.md#retention-deletion), [ui](../architecture/components.md#ui), [contract-manifest](../architecture/components.md#contract-manifest), [contract-rest](../architecture/components.md#contract-rest), [contract-runtime-driver](../architecture/components.md#contract-runtime-driver), [contract-workload-proxy](../architecture/components.md#contract-workload-proxy), [contract-db](../architecture/components.md#contract-db) |
| [user-accounts](user-accounts.md) | Implemented | [projects-auth](../architecture/components.md#projects-auth), [api](../architecture/components.md#api), [ui](../architecture/components.md#ui), [store](../architecture/components.md#store), [contract-rest](../architecture/components.md#contract-rest), [contract-db](../architecture/components.md#contract-db) |
| [workload-logs](workload-logs.md) | Implemented | [logs-metrics](../architecture/components.md#logs-metrics), [pipelines-queue](../architecture/components.md#pipelines-queue), [serving](../architecture/components.md#serving), [notebooks](../architecture/components.md#notebooks), [storage](../architecture/components.md#storage), [ui](../architecture/components.md#ui), [contract-rest](../architecture/components.md#contract-rest) |
