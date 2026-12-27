# Workload logs: show the original, keep a step's with its outputs

> Status: Implemented. Replaces [service-notebook-logs](service-notebook-logs.md) and the log
> half of [log-metric-storage-backend](log-metric-storage-backend.md).

## Problem

Every line a step, service or notebook server prints is copied into the
statistics store, and the pages read the copy. The copying began when workers
on other machines sent their lines to a central server (`967ba8bf`,
2026-06-19). Those workers are gone: the server that answers the page now runs
the workload itself, with the original next to it.

The copy is what fails. Measured on a k8s cluster, 2026-12-27:

- A running service's new lines were not stored. The reader opens the pod's log
  once, and when the stream ends (here at once: the node was out of inotify
  instances) nothing opens it again.
- One line over 64 KB (a progress bar) ended the log of a step.
- Of 20,000 fast lines 15,615 were stored. Baremetal stored all of them.
- Each restart of Piper stored a service's and a notebook's whole pod log
  again, with the time of the restart: 187 lines, 45 of them distinct.

K8s has three hand-written readers for this, docker and baremetal one each.
A deleted run leaves its lines behind, because their retention is separate.

## Rule

- **Each runtime keeps its workloads' logs by its own rules, and Piper shows
  them live from there.**
- **Only a step's log is stored, in the artifact store with the step's outputs,**
  because a step is looked at after its container is gone.

## Non-goals

- Searching the logs of several runs at once. Whoever needs that collects the
  containers' logs with their own tool.
- Logs of ended deployments in History, or of viewers.
- Settings for sizes and times.

## Design

### Reading: the driver's job, one contract

A service, notebook and pipeline driver each answer the same call:

```go
// Logs calls emit for every line after cursor ("" is the first line there is).
// With follow it returns when the source ends or ctx does, else after the last
// line there is now.
Logs(ctx, <row or step>, cursor string, follow bool, emit func(Line) error) error

// RemoveLog deletes what the driver keeps of the log outside the workload (the file
// on baremetal; nothing elsewhere). Services and notebook servers only, on delete.
RemoveLog(<row>) error

type Line struct { Cursor string; Ts time.Time; Stream, Text string }
```

`Cursor` is the driver's own mark and opaque to everyone else.

| Runtime | Original | Cursor |
|---|---|---|
| k8s | the newest pod's container log, with `Timestamps` | pod and the line's time |
| docker | the container's log, with timestamps | the line's time |
| baremetal | the log file | byte offset in the current file; negative in `<file>.1`, counted back from its end |

There is one implementation per runtime, shared by its three drivers, and it has
no limit on a line's length. A cursor of a pod that was replaced means the new
pod's first line. A baremetal file shorter than the cursor was cut or started again: reading
goes on from its start, as `tail -F` does.

`internal/statsapi`'s stream becomes the one caller. While the workload is
running it calls `Logs` again from the last cursor whenever the source ends, so
an interrupted stream goes on. The SSE `id` is the cursor, so a browser that
reconnects goes on too. Nothing runs when nobody is looking, and nothing is
remembered across a restart of Piper.

### Masking

- **Steps:** the agent masks, on every runtime, before a line leaves it.
- **Services and notebook servers:** the driver masks what it emits. K8s takes the
  values from the workload, as today. Docker and baremetal resolve the row's `env`
  again; the Jupyter token is in the row.

### Storing: only a step, by its agent

The agent already sees all output of the step and uploads its outputs. It now also
writes the output to a file, on every runtime as it does on baremetal, and uploads
that file when the command has ended, whether it succeeded or not:

    projects/<p>/runs/<run>/<step>.<attempt>.log      objectkey.StepLog

Each line is `<RFC3339Nano time> <stream> <text>`, today's format of the baremetal
file. The key is beside the step's folder and not in it, because the folder is
cleared before each attempt and the log of a failed attempt is worth keeping. It is
under the run, so deleting the run or its artifacts deletes it.

On docker and k8s the agent also prints the masked lines, which is the live log. On baremetal
the file is the live log, and the agent's own output goes nowhere. The file is removed once it
is stored.

A stop does not lose it: the agent outlives the command it stops, so a step that was
cancelled or ran out of time is stored as well, when the command ends within the stop's
grace period. In a container a stop signals only the agent (PID 1), so it passes the signal on.
Failing to store the log does not fail the step; the agent prints why.

**Which one a page shows:** the stored file of the step's current attempt if there
is one, else the live log. Older attempts are in Files. The stored file has other cursors than
the live log, so a stream that showed live lines sends `reset` and then the stored log whole.

### Step metrics

`PIPER_METRIC` lines are read from the stored log when the step's result is accepted,
where `.metrics.json` is recorded today, and keep their own times. This changes what
the README promises: points appear when the step ends, not while it runs, and a metric
alert rule fires then. A step whose log could not be stored has none.

Metrics themselves stay in the statistics store with its external backends.

### How long the originals live

| Runtime | Who limits it | Gone when |
|---|---|---|
| k8s | the kubelet's log rotation | the pod is |
| docker | the Docker daemon's logging configuration | the container is |
| baremetal | the process driver | the service or notebook is deleted, or started again |

Docker's `json-file` default has no limit, and that is the administrator's setting:
Piper documents it and does not override it per container.

On baremetal the file is ours and has no limit today. The process driver opens it for
appending, and when it passes 10 MB copies the whole lines of its last 10 MB to `<file>.1` in
place of the last one and empties it. `Logs` reads `.1` first. It does this while it runs; a file that grew while
Piper was down is cut at the next start.

### Removed

- `internal/logsink`, `internal/logstore`'s log half, the `logs` table, and the copying
  in all three runtimes: the k8s readers and their `logCancels`, `directruntime.followLog`
  with its saved offset, `docker.StreamLogs`' sink, `processlog.FollowToSink`.
- `statsstore.LogBackend`, the log halves of Elasticsearch and ClickHouse and of the spool,
  `stats.logs.*`, and the Log Viewer's notice about the statistics backend.
- The run ids `svc:<name>` and `nb:<name>`.
- `cursor`, `limit`, `since`, `until` and `search` of `GET …/logs`; no page uses them, the
  viewer searches in the browser.

## Order of work

1. Services and notebook servers: the drivers' `Logs`, the stream over it, the baremetal
   file limit; their copying goes.
2. Steps: the same `Logs`, the agent stores the file, metrics from it; everything in
   "Removed" that is left goes.

Each is complete by itself, and 2 uses 1's readers unchanged.

## Limits

- A service's log is gone with its pod or container, and a restarted container's earlier
  log is not shown.
- A step whose container is killed as a whole (out of memory on k8s, a lost node, a command
  that does not end within the grace period) stores nothing. On k8s its
  pod still shows the log until the Job is removed (24 h by default).
- The run page shows a step's current attempt. The logs of earlier ones are in Files, which only
  project admins open.
- Lines of a baremetal service carry no time, because the program writes the file itself.
- On k8s a line is not split into stdout and stderr while live. It is once stored.
- On baremetal a viewer that follows across a cut can miss the lines written right before it;
  reading again shows them.
- On k8s a step that ran out of time can be reported before its agent has stored the log. The
  log is still shown, but its `PIPER_METRIC` lines are not recorded.

## Tree nodes changed

- L1: [logs-metrics](../architecture/components.md#logs-metrics) (owns metrics and the log
  stream, no stored lines), [serving](../architecture/components.md#serving),
  [notebooks](../architecture/components.md#notebooks),
  [pipelines-queue](../architecture/components.md#pipelines-queue), [storage](../architecture/components.md#storage),
  [ui](../architecture/components.md#ui).
- L2: [runtime-drivers](../playbooks/backend/runtime-drivers.md) (the accepted limits on
  following logs go), [pipelines](../playbooks/backend/pipelines.md) (step metrics),
  [storage](../playbooks/backend/storage.md) (the new key),
  [serving](../playbooks/backend/serving.md), [notebooks](../playbooks/backend/notebooks.md);
  README "Step metrics", `config/piper.yaml`.

## State: new or changed owners

| State | Owner | Written by | Read by |
|---|---|---|---|
| `<step>.<attempt>.log` | the run | the step's agent, once | log routes, metrics, Files |
| baremetal log file and `.1` | the process driver | the process; the driver cuts it | the driver |

The `logs` table leaves the baseline schema. There is no migration (ADR 0008): a database made
before keeps the table, and nothing reads it.

## Interfaces changed

- [contract-rest](../architecture/components.md#contract-rest): `GET …/logs/stream` keeps its
  address and events, and gets `reset`; `GET …/logs` answers the whole log as plain text.
- The service, notebook and pipeline driver contracts get `Logs` and lose the log sink.
- `piper agent exec`: `--log-file` goes; the agent derives the path from the task.

## Interactions with existing features

- Project scoping: the handler finds the row or run in the project first, as today; the key is
  under the project.
- Deletion: the run's prefix covers the stored log; a project's covers all. An original goes with
  its workload.
- Status machines: none. "Still running" is read from the row and never decided by a log.
- Runtimes: above. After a restart of Piper nothing has to be picked up again.
- Retention: `runTTL` and `artifactTTL`, as for outputs.
- Auth: unchanged, a service's and a step's log for viewers, a notebook's for members. A
  workload gets no new access: a step may already write its project's files.
- Storage backend: any, through the store access the agent has for outputs.
- Remote Member: the stream is relayed as today; the file is in the Member's store.
- A service's failure reason is its last line today, kept by a sink. It is read with `Logs`
  before the driver removes the workload.

## Conflicts with principles and ADRs

None. It removes a second copy (one owner per piece of state) and lets each runtime do what it
does (ADR 0001). The external log backends were an option added by
[log-metric-storage-backend](log-metric-storage-backend.md), not by an ADR.

## Alternatives

- **Repair the copying on k8s** (one reader with a position). Smaller now, but keeps a copy
  nobody needs for services and notebooks, and needs a rule for restarts.
- **The server reads a step's log when it ends** and stores it. Works when the container was
  killed, but on k8s a cancelled or timed-out step's pod is already deleted, and the API returns
  only what the kubelet has not rotated away.
- **Keep Elasticsearch and ClickHouse for logs as an option.** Two ways to store and read a step's
  log, for a search across runs that no page offers.
- **Record metrics while the step runs.** Needs the server to follow every step's output again,
  which is the part that failed.

## Test plan

- One contract test for `Logs`, run on every runtime: all lines, a 1 MB line, going on from a cursor,
  a source that ends early while the workload runs.
- Agent: the file is stored after success, failure and a stop; secrets are masked; a second
  attempt leaves the first one's file.
- Baremetal: the file stays under its limit, and is gone after a delete.
- On the cluster: the four cases of "Problem" again, and a restart of Piper in the middle of each.

## Rollout notes

Stored logs of earlier runs are gone after the upgrade. `stats.logs` in a configuration file is
refused at start, like any unknown key.
