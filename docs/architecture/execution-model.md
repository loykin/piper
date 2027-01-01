# Execution Model

> Read this when: you need to know why there is no worker, who owns run state, or how a runtime result reaches the queue.

## Direct, in-process execution

Piper owns pipeline, notebook, and serving execution directly and in-process.
There is no remote worker, no gRPC worker tunnel, and no "server vs worker"
role split — a single Piper server is the whole installation for a given
`runtime.type` ([ADR 0001](../decisions/0001-one-runtime-per-installation.md)).
This is unrelated to Home/Member federation, which relays *management*
requests between separate Piper installations, not workload dispatch
([ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md),
[design/federation.md](../design/federation.md)).

- `runtime.type` (`k8s` | `docker` | `baremetal`) names the one runtime of an
  execution plane; there is no other execution mode. A Member requires it.
  A Home that leaves it empty runs no execution plane at all (a
  control-plane-only Home, [design/control-execution-split.md §4](../design/control-execution-split.md#4-control-plane-only-home)):
  it then needs at least one remote Member, and `cmd/piper/config`
  (`validateDeployment`) says so before the server is constructed.
- The server drives its configured Kubernetes client, Docker daemon client,
  or subprocess supervisor directly. Pipeline, notebook, and serving
  dispatch, cancellation, observation, and recovery never leave the process
  except to talk to the infrastructure itself (the K8s API, the Docker
  daemon, or a spawned subprocess). The server owns the Job, container,
  process, StatefulSet and Deployment lifecycle for all three domains.
- Artifact storage is the one outbound exception. Docker and Kubernetes
  pipeline steps, whatever the storage backend, call back to the server's
  `/store` endpoint over HTTP with a token that admits only their own
  project's keys; they never hold the store's own credentials. The exact
  keys, routes and token rules are in the [storage playbook](../playbooks/backend/storage.md#configuration-and-reachability).

## State ownership — the server is authoritative

Which component writes which run, step and other state today is in
[components.md](components.md#pipelines). The rules:

- A step, a notebook and a service follow one rule: the runtime's driver alone
  judges what state the workload is in and reports it, its end included; the
  server's one writer for that kind (`Queue`, `notebook.StatusSink`,
  `serving.StatusSink`) stores the report and ignores one that changes
  nothing. A manager asks the driver to start or stop; it does not record what
  the driver would report. It writes only what no driver sees: that a start was
  asked for (`starting`), and that the driver refused it (`failed`). For a
  notebook or service on docker and baremetal the judge is `hostserver.Runtime`,
  one implementation for both kinds.
- A notebook or a service is replaced, never changed in place: a stop deletes
  everything the runtime has for it (a notebook's volume stays), and a restart
  or redeploy stops first and then creates. So a name has one workload or
  none, what the driver sees of it is always about the present run, and no
  driver keeps a copy of what it reported. On baremetal a service or a TensorBoard has
  a work directory in place of a container's filesystem: new at each start, deleted at
  the end.
- What a workload needs before it serves (installing packages, `prepare`) runs
  inside the workload: its process, container or pod. Piper starts it, stops it
  and looks at its state; it runs none of it itself. So a start survives a
  restart of Piper like everything else the runtime has, and a stop is the
  runtime's. The one exception is a docker image pull, which must end before
  there is a container. A limit: on docker, a notebook or service whose image is
  being pulled when Piper ends stays `starting` until it is stopped or deleted.
- A stop ends the workload in whatever state it is, and the driver that starts
  it is the one that knows the state. All three kinds do the same:

  | The workload is | A stop, cancel or delete |
  |---|---|
  | waiting for its image (docker), or a pending pod (k8s) | ends the wait; what started all the same is stopped |
  | there: installing, preparing or serving | stops it, by force after the grace period |
  | over | removes what is left |

  So a start runs in the driver's own goroutine, never in the request that
  asked for it, and nothing of a run exists once its stop has returned.
- All run/step state is owned by the server and persisted to SQLite/Postgres
  through `internal/pipeline/run` (`Repository`, `StepRepository`, implemented in
  `internal/store/sqlite` and `internal/store/postgres`). Direct-runtime
  drivers never write to these repositories directly.
- `internal/queue/queue.go`'s `Queue` is the single in-memory scheduler.
  `transitionTaskLocked` is the only point through which a task/step status
  changes. A run reaches a terminal status only through the repository's
  compare-and-swap `FinalizeStatusCAS`, so the DB row — not the in-memory
  map — is the source of truth for "is this run done". `endRunLocked`
  is its only caller, for a tracked run (`finalizeRunLocked`) and for one the
  queue does not have (`FailRun`, and `Cancel` of an untracked run); the CAS
  leaves an already-terminal run alone, and then nothing is emitted.
- Every runtime (`k8s`, `docker`, `baremetal`) reports task completion through
  the same `Queue.Complete` / `CompleteRecording` validation path — there is no
  second, looser path to mutate state. `completeLocked` rejects a report that
  doesn't come from the runtime the task was assigned to, ignores duplicate
  and stale-attempt reports, and returns an error for a report from a future
  attempt.
