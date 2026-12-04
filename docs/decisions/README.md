# Architecture Decision Records

One file per decision, numbered in order and never renumbered. The format is
Michael Nygard's ([adr.github.io](https://adr.github.io/)): context,
decision, consequences. An accepted ADR is not rewritten. To change the
decision, write a new ADR and set the old one's status to
`Superseded by NNNN`.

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
| [0005](0005-storage-configured-in-one-place.md) | Artifact storage is configured only in the server config | Accepted |

Open decisions waiting on the owner are listed in
[architecture/overview.md §7](../architecture/overview.md#7-open-decisions).
Each becomes an ADR once decided.

## Template

```markdown
# NNNN. <Decision as a short imperative sentence>

- Status: Proposed | Accepted | Superseded by NNNN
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
