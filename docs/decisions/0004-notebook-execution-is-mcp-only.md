# 0004. Notebook executions are created only by MCP tools

- Status: Accepted
- Date: 2026-10-22

## Context

The notebook execution service was designed with both a REST and an MCP
entry point. A person who wants to run a notebook non-interactively already
has a path: a pipeline built from a template. A second human path through REST
duplicated it without a use case. It also made the approval policy harder to
reason about.

## Decision

Only the MCP tools `piper_execute_notebook` and `piper_execute_cell` create
notebook executions. REST and the UI (the Agent Access page) list, approve,
deny and cancel them. `POST /notebooks/{name}/executions` was removed. The MCP
endpoint admits viewers for its read tools, so the execute tools check the
member role themselves.

## Alternatives considered

- **Keep REST creation alongside MCP.** Rejected: it gives people two ways to
  run a notebook and doubles the surface the approval policy must cover.

## Consequences

- Removing the REST endpoint is a breaking change for any external client
  that used it.
- Rules: [notebooks playbook](../playbooks/backend/notebooks.md). Full design:
  [Jupyter execution + MCP](../design/jupyter-mcp-execution.md).
