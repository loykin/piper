# Read the logs of services and notebook servers

> Status: Superseded by [workload-logs](workload-logs.md)

## Problem

Every runtime writes the output of services (`svc:<name>`) and notebook servers
(`nb:<name>`) to the log store, and nothing reads it: `GET /runs/svc:<name>/…/logs`
answers "run not found", and no page shows it. The writer was built in June 2026 and the
reader never was. A failed service shows its last line as the reason; for a running one
that answers wrongly there is nothing (three of five users of the usability test looked
for it).

The KServe models web app shows the live log of the model server's pod.

## Non-goals

- A new store, retention setting or log format.
- Logs of ended deployments in History.
- Logs of viewers, which are not stored.

## Design

1. **Redact the Jupyter token first.** It is a start argument, and the Jupyter image
   prints its arguments, so it can be in the stored log in plain text. Both notebook
   drivers already redact the values of `options.env`; the server's own token joins that
   list. Without this step a viewer could read it. This holds whether or not the rest is built.
2. **One reader.** The cursor reading and streaming in `internal/pipeline/run/handler.go`
   moves out of the run handler and takes the log's key and "has it ended". The run routes
   use it; it is not copied.
3. **Routes** beside the resource, as for a step:
   `GET /services/{name}/logs`, `…/logs/stream`, `GET /notebooks/{name}/logs`,
   `…/logs/stream`. The handler checks that the row exists in the project and builds the
   key; the key itself is never part of the API.
4. **One viewer.** `LogViewer` takes the stream's address instead of a run and step, and
   the service and notebook panels show it.

A name's log is one stream across redeploys, in time order. That is a limit, not
something to split.

## Limits

These come from how the lines are written, which this change does not touch:

- After a restart of Piper, baremetal and docker store no more lines of a service or
  notebook server that kept running, until it is started again. K8s reads the pod's log
  from its beginning, so its earlier lines are stored a second time.
- On k8s the log starts when the workload is ready. Before that, and for one that never
  was, the reason on the page is what there is.
- The viewer reads a log from its oldest line, as for a step.

## Tree nodes changed

- L1: [logs-metrics](../architecture/components.md#logs-metrics) (who reads),
  [serving](../architecture/components.md#serving),
  [notebooks](../architecture/components.md#notebooks), [ui](../architecture/components.md#ui).
- L2: [serving](../playbooks/backend/serving.md), [notebooks](../playbooks/backend/notebooks.md).

## State: new or changed owners

None. Rows keep their only writer (`internal/execplane`).

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest): four read routes.

## Interactions with existing features

- Project scoping: the row is looked up in the project first; another project's is 404.
- Deletion: `PurgeProjectLogs` and the `stats` retention job already cover these rows.
- Runtimes: all three write already. What a restart of Piper does to them is listed in
  Limits.
- Auth: a service's log is for viewers, like a step's. A notebook server's needs the role
  its proxy needs.
- Remote Member: project routes are relayed by the Home, streams included.

## Conflicts with principles and ADRs

None. The alternative that also removes the unread state is to stop storing it.

## Alternatives

- Stop storing these logs. Simpler, but a running service then cannot be looked into
  without access to the host or cluster.
- Accept `svc:` and `nb:` as run ids in the run route: puts two other resources behind
  the run's lookup and roles.
- Read the pod, container or file directly: one reader per runtime.

## Test plan

Token redaction on each notebook driver; route contract and cross-project 404; the reader's
existing tests moved with it; the panel in the browser on baremetal and through the Home on k8s.

## Rollout notes

Notebook log lines stored before step 1 keep their token until retention removes them.
Every start of a server makes a new token, so an old line opens nothing after the next start.
