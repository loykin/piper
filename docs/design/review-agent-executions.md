# Review what an agent ran

> Status: Implemented

## Problem

An admin approves an agent's code on the Agent Access page and can then no longer
see it: `GET /notebook-executions/{id}/code` answers 409 for every status but
`awaiting_approval`, and the page shows only the path of the result notebook,
in a hidden folder JupyterLab does not list. A succeeded cell can be found in
the notebook itself; a failed, cancelled or timed-out one is visible nowhere
in the UI (usability walkthrough 2026-12-25, scenario T15).

Nothing is missing underneath. Every execution that ran leaves its code and
outputs in the result notebook (`ResultPath`), and an MCP client can already
read it (`…/notebook-executions/{id}/result`). Only the reviewer cannot.

One thing must change before the result can be shown as "what this run did":
a whole-notebook run starts from the document with its old outputs, so when it
stops early the cells it never reached still carry an earlier run's. The user's
own notebook is not touched then, and nobody but an MCP client reads the result
today, so this harms little now; on a review page it would be wrong.

## Non-goals

- No copy of code or output in the database, and no second summary of a run
  ([jupyter-mcp-execution §5.3](jupyter-mcp-execution.md)).
- No notebook viewer: HTML, widgets and editing stay in JupyterLab.
- No live output while a cell runs.
- No review while the notebook server is stopped. The result is a file on its
  volume, read through its Jupyter, as the code to approve already is. This is
  a limit, and the page says so.

## Design

The endpoint stops being about approval and becomes what it always could be:
the cells of an execution.

`GET /notebook-executions/{id}/cells` replaces `…/code`, for every status. It
returns the cells the execution runs or ran, read from one document:

| Execution | Document | `outputs` |
|---|---|---|
| not ended | the one that will run (`loadCode`, as today) | absent |
| ended | the result notebook | what the execution produced |

- Both go through `loadCode`, so the code is always checked against
  `source_sha256`: what is shown after a run is the code that was requested and
  approved, or a `content_conflict` that says it is not. Outputs have no such
  check: the file is on a volume the notebook's user can write.
- An execution that ended before its result was saved (denied, cancelled in the
  queue, no kernel) has no result notebook when it was for a whole notebook. The
  answer is 404 "this execution ended without a result". A cell execution's
  code was staged there on request and is still shown, without outputs.
- `runExecution` clears the outputs of the cells it is about to run, so the
  result notebook holds only what this execution produced. papermill does the
  same when it starts a notebook; nbclient (`nbconvert --execute`) clears a cell
  only when it gets there, as Piper does now. MCP readers get the correction too.
- `outputs` are the notebook format's own output objects, already capped per
  cell by `notebook_execution.inline_output_bytes`, with its marker when cut.

The detail panel shows one "Cells" section in every status, the present code
section with outputs under each cell. It renders streams, errors, `text/plain`
and PNG/JPEG images. HTML and scripts are never rendered: the page has the
reviewer's session, and the output comes from an agent. Jupyter does the same
with output the reader did not produce (untrusted HTML is sanitized, JavaScript
never runs, [Security in Jupyter](https://jupyter-notebook.readthedocs.io/en/v6.5.2/security.html));
a data frame still shows, through its `text/plain` form.

Removed: the `awaiting_approval` condition in `Service.ExecutionCode` and in
the UI hook, the 409 for other statuses, and the name `code`.

## Tree nodes changed

- L1 [notebooks](../architecture/components.md#notebooks): "Interfaces" names
  the cells of an execution as readable in every status.
- L1 [ui](../architecture/components.md#ui): no rule changes; the detail panel shows
  what the endpoint returns.
- L2 [notebooks playbook](../playbooks/backend/notebooks.md): where the cells
  come from, and that a run clears old outputs first.
- [jupyter-mcp-execution](jupyter-mcp-execution.md) §5.3, §6.1, §7 table, §9.3
  and §14 follow; [usability](../playbooks/qa/usability.md) T15 expects the
  output in the panel.

## State: new or changed owners

None. The result notebook keeps its one writer, `execution.Service`.

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest):
`GET /notebook-executions/{id}/code` becomes `…/cells`, role viewer as before;
schema `NotebookExecutionCells` with `edit_mode` and
`cells[{index, id, source, outputs?}]`. No alias
([ADR 0008](../decisions/0008-no-pre-release-compatibility.md)). MCP is
unchanged.

## Interactions with existing features

- [x] Project scoping: the execution is looked up under its project; another
  project's id → 404, unchanged.
- [x] Deletion / cascade: the result lives and goes with the volume; the
  execution row stays and then has no cells to show.
- [x] Status machines: none touched.
- [x] Runtimes: the same Jupyter Contents call on all three.
- [x] Retention: none added; result files stay until their volume is purged,
  as today.
- [x] Auth / roles: a viewer can already read any notebook document and the
  code awaiting approval, so outputs open nothing new.
- [x] Storage backend: not involved.
- [x] Remote Member: relayed like the endpoint it replaces.

## Conflicts with principles and ADRs

None. ADR 0004 keeps creation with MCP; this only reads. ADR 0012 applies:
code is shown as written. P5: the old endpoint is replaced, not joined by a
second one.

## Alternatives

- **A second endpoint `/result` beside `/code`.** Two routes for the cells of
  one execution, and the UI would choose by status.
- **The UI reads `GET /notebooks/{name}/documents?path=<result_path>`.** No
  backend change, but the browser would have to know which cell ran and check
  the hash, both of which belong to the server.
- **A link that opens the result in JupyterLab.** Needs the member role, starts
  a session on the agent's kernel, and the folder is hidden there.
- **Store outputs in the database.** Survives a stopped server, at the price of
  a second copy of what the file holds; rejected before (§5.3).

## Test plan

- Service: cells for each ended status and both kinds; a failed whole-notebook
  run shows no outputs for cells it never reached; changed result code →
  `content_conflict`; no result → 404.
- Contract: OpenAPI schema and role tests.
- UI: `execution-approval.spec.ts` covers approval, a finished cell with text,
  an error and an image, HTML not rendered, and a stopped server.
- Real Jupyter: succeeded, failed, cancelled; then usability T15 again.

## Rollout notes

No migration and no configuration. Executions made before the change show
their cells too, since their result notebooks exist; an old whole-notebook run
that stopped early may still show outputs from before it.
