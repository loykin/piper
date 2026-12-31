# Runs that an AI agent asks for

> Status: Implemented. The tree holds the lasting rules:
> [pipelines-requests](../architecture/components.md#pipelines-requests) (the
> owner), [contract-mcp](../architecture/components.md#contract-mcp),
> [pipelines playbook](../playbooks/backend/pipelines.md#runs-over-mcp) and
> the README section "Connect an AI agent (MCP)". This doc keeps only why.

## Problem

An agent could read experiments over MCP but not start a run, so it could not
try the next set of parameters. Its token opens nothing but MCP
([ADR 0011](../decisions/0011-agent-tokens-authenticate-only-mcp.md)).

## Non-goals

- No run of YAML an agent sends, only of saved template versions. An agent can save one:
  [agent-saved-templates](agent-saved-templates.md).
- No approval for people: Run and Sweep in the UI, REST and schedules start as before.
- No rerun, retry or deploy over MCP. Logs and artifacts are
  [a change of their own](agent-reads-logs-and-artifacts.md).

## Key choices and why

- **The policy notebook executions follow, not a second one.** An agent that may
  run any notebook code gains nothing from a stricter rule for saved pipelines,
  and one switch is easier to reason about. A project set to `allowed` for
  notebooks therefore lets agents start pipelines too.
- **A table of its own, `run_requests`.** A run that waits is not a run: a
  `runs` status for it would reach the queue, retention, statistics and every
  list. A notebook execution's row is about cells and a kernel.
- **One request, one or many runs.** A single run is a sweep of one, so approval,
  validation and starting have one path, the lifecycle's `StartSweep`.
- **The request's id is the operation id.** Approving moves the row to `starting`
  first. When the server stops before the runs exist, the next one starts the
  request again and `startOnce` answers with the runs that are there.
- **Checked when asked and again when started.** The agent learns of a wrong
  parameter at once and an admin never reviews a request that cannot start. A
  template deleted or a credential disabled meanwhile fails the request, with the reason.
- **The runs are the requester's** (`created_by`), whoever approves.

## Interactions with existing features

- Scoping: every row under one project; the FK cascades with the project.
- Status: `runrequest.Service` is the only writer; every move names the status it
  leaves, so of two decisions at once one wins. The runs' status stays the queue's.
- Runtimes: none is touched. Remote Member: served by the owner, over the relay.
- Retention: none, like notebook executions; at most 100 requests wait per project.
- A run deleted later leaves its id in the request, whose link then says not found.

## Alternatives

- Holding the MCP call open until an admin decides: clients time out, and a restart loses it.
- Letting an agent approve its own request when its holder is an admin: the approval would then say nothing.
