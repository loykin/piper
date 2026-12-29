# Architecture Decision Records

One file per decision, numbered in order and never renumbered. The format is
Michael Nygard's ([adr.github.io](https://adr.github.io/)): context,
decision, consequences. An accepted ADR is not rewritten. To change the
decision, write a new ADR and set the old one's status to
`Superseded by NNNN` (or `Superseded in part by NNNN` when the new ADR
replaces only part of it).

Write an ADR when a choice between real alternatives constrains later work,
for example removing a subsystem or picking one model over another. Rules that
follow from a decision go in a [playbook](../playbooks/), which links back
here.

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-one-runtime-per-installation.md) | Each installation drives one runtime in-process; no worker tunnel | Accepted |
| [0002](0002-no-general-soft-delete.md) | No general soft-delete; drop the FK or rely on retention instead | Accepted |
| [0003](0003-executor-knows-no-tools.md) | The step executor runs commands only; templates carry tool knowledge | Accepted |
| [0004](0004-notebook-execution-is-mcp-only.md) | Notebook executions are created only by MCP tools | Accepted |
| [0005](0005-storage-configured-in-one-place.md) | Artifact storage is configured only in the server config | Superseded in part by [0009](0009-remove-the-legacy-storage-yaml-refusal.md) (the `storage.yaml` refusal) |
| [0006](0006-federate-installations-for-several-runtimes.md) | Several runtimes are operated by federating installations (Home/Member) | Accepted |
| [0007](0007-projects-isolate-workload-data.md) | Projects isolate workload data on docker/k8s; workloads reach storage only through `/store` | Accepted |
| [0008](0008-no-pre-release-compatibility.md) | Pre-release: no compatibility for data, config or stored specs | Accepted |
| [0009](0009-remove-the-legacy-storage-yaml-refusal.md) | Remove the legacy `storage.yaml` startup refusal | Accepted |
| [0010](0010-separate-control-and-execution-planes.md) | Separate the control plane from the execution plane structurally; the Local Member is reached only through the Member boundary | Accepted |
| [0011](0011-agent-tokens-authenticate-only-mcp.md) | Agent tokens are project-scoped, role-capped, and authenticate only the MCP endpoint; `mcp.enabled` is removed | Accepted |
| [0012](0012-definitions-are-returned-as-stored.md) | Definitions are returned as stored; secrets go in `credentialRef`, redaction is for runtime output only | Accepted |
| [0013](0013-a-design-edit-rewrites-the-template-yaml.md) | A Design edit rewrites the whole template YAML; the text is untouched otherwise | Accepted |
| [0014](0014-schema-changes-are-new-migration-files.md) | After a release the schema changes by a new migration file; a released file is not edited | Accepted |

The decisions behind the architecture overview's target are listed in
[architecture/overview.md §7](../architecture/overview.md#7-decisions).

## Template

```markdown
# NNNN. <Decision as a short imperative sentence>

- Status: Proposed | Accepted | Superseded by NNNN | Superseded in part by NNNN
- Date: YYYY-MM-DD

## Context

What forces are at play, and what problem made a decision necessary.

## Decision

What we do, stated so it can be checked.

## Alternatives considered

What else was on the table and why it lost.

## Consequences

What becomes easier, what becomes harder, and which playbook rules follow.
```
