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
[components.md](components.md#pipelines). Today `runs.status` has a second
writer that bypasses the CAS below (`internal/runlifecycle`, listed under
[shared writers](components.md#shared-writers-known)); the rules below are
the intended ownership.

- All run/step state is owned by the server and persisted to SQLite/Postgres
  through `internal/pipeline/run` (`Repository`, `StepRepository`, implemented in
  `internal/store/sqlite` and `internal/store/postgres`). Direct-runtime
  drivers never write to these repositories directly.
- `internal/queue/queue.go`'s `Queue` is the single in-memory scheduler.
  `transitionTaskLocked` is the only point through which a task/step status
  changes. A run reaches a terminal status only through the repository's
  compare-and-swap `FinalizeStatusCAS`, so the DB row — not the in-memory
  map — is the source of truth for "is this run done". `finalizeRunLocked`
  is the normal path; cancelling a run that is not tracked in memory calls
  `FinalizeStatusCAS` directly, and the CAS leaves an already-terminal run
  alone.
- Every runtime (`k8s`, `docker`, `baremetal`) reports task completion through
  the same `Queue.Complete` / `CompleteApplied` validation path — there is no
  second, looser path to mutate state. `completeLocked` rejects a report that
  doesn't come from the runtime the task was assigned to, ignores duplicate
  and stale-attempt reports, and returns an error for a report from a future
  attempt.
