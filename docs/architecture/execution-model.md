# Execution Model

> Read this when: you need to know why there is no worker, who owns run state, or how a runtime result reaches the queue.

## Execution Model — Direct, In-Process, No Worker Tunnel

Piper owns pipeline, notebook, and serving execution directly and in-process.
There is no remote worker, no gRPC worker tunnel, and no "server vs worker"
role split — a single Piper server is the whole installation for a given
`runtime.type`. (This is unrelated to the Home/Member tunnel,
which federates *management* across separate Piper installations — see
`internal/membertunnel` and `proto/member.proto` — not workload dispatch.)

- `runtime.type` (`k8s` | `docker` | `baremetal`) is **required** — there is
  no empty-string fallback and no other execution mode. `cmd/piper/config`'s
  `validateRuntime` rejects an empty `runtime.type` with a clear error before
  a `*Piper` is ever constructed.
- The server drives its configured Kubernetes client, Docker daemon client,
  or subprocess supervisor directly. Pipeline/Notebook/Serving dispatch,
  cancellation, observation, and recovery never leave the process boundary
  except to talk to the infrastructure itself (the K8s API, the Docker
  daemon, or a spawned subprocess).
- Artifact storage is the one legitimate outbound exception: Kubernetes Job
  pods and Docker containers may need to reach Piper's own file-backed
  artifact store over HTTP (`runtime.workload_url` /
  `runtime.docker.workload_url`), guarded by `ServerConfig.WorkloadToken` and
  `workloadTokenMiddleware` on the `/store` route group — the mechanism is
  still real and load-bearing; don't remove it while any runtime uses the
  built-in file store.

## Runtime ownership

- `runtime.type: k8s|docker|baremetal` moves **pipeline** Job/container/process
  lifecycle ownership into the Piper server.

## State Ownership — Master Is Authoritative

- All run/step state is owned by the master and persisted to SQLite/Postgres
  through `pkg/pipeline/run` (`Repository`, `StepRepository`, implemented in
  `internal/store/sqlite` and `internal/store/postgres`). Direct-runtime
  drivers never write to these repositories directly.
- `internal/queue/queue.go`'s `Queue` is the single in-memory scheduler.
  `transitionTaskLocked` is the only point through which a task/step status
  changes; `finalizeRunLocked` is the only point through which a run reaches
  a terminal status, using a compare-and-swap (`FinalizeStatusCAS`) so the DB
  row — not the in-memory map — is the real source of truth for "is this run
  done."
- Every runtime (`k8s`, `docker`, `baremetal`) reports task completion through
  the exact same `Queue.Complete` validation path — there is no second,
  looser path to mutate state. `queue.go`'s `completeLocked` rejects a report
  that doesn't come from the runtime the master actually assigned the task
  to, and ignores duplicate/stale/future-attempt reports.
