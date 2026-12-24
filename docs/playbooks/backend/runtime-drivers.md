# Runtime Drivers (k8s / docker / baremetal)

> Read this when: changing any pipeline, notebook or serving driver, or anything that talks to the K8s API, the Docker daemon or a subprocess.
> Parent: [components.md#contract-runtime-driver](../../architecture/components.md#contract-runtime-driver)

Rules shared by every direct-runtime driver. Domain-specific rules are in [pipelines](pipelines.md), [notebooks](notebooks.md) and [serving](serving.md); why the runtime is in-process is in [the execution model](../../architecture/execution-model.md).

## One runtime, chosen once

- Each installation runs one runtime. `internal/execplane/runtime_composition.go`
  picks every runtime-specific implementation once: the pipeline backend
  (which is also the pipeline gate, `pipeline.RuntimeValidator`), the
  notebook and serving drivers (for docker and baremetal: the local driver
  with the docker or process backend), the workload access strategies
  (`composeAccess`), the runtime defaults (`RuntimeConfig.withDefaults`:
  k8s Job TTL 24h, runner image `ghcr.io/loykin/piper:latest` with
  `IfNotPresent`, docker/baremetal concurrency 4) and what the settings API
  reports (`composeRuntimeSettings`). A difference between runtimes is a
  method or value on the owner's interface that each implementation
  provides (`ValidateSpec`, `ValidatePipeline`, `ModelDir`, `DirectSteps` vs
  `StoreSteps`), never an `if runtime == …` on a shared path.
- Runtime names live in `internal/manifest/runtime.go`
  (`manifest.RuntimeBaremetal/Docker/K8s`). Outside composition and config
  validation (`internal/execplane/config.go`, `cmd/piper/config/validate.go`,
  `cmd/piper/commands/config.go`) no Go code compares them: a driver passes
  its own name as a value to `manifest.ValidateRuntimePlacement`.
  `scripts/check-runtime-names.sh` (`make lint`) fails on a runtime-name
  literal, comparison or switch elsewhere, and on a frontend file outside
  the authoring forms that reads `runtime.type` or names a runtime.

## Lifecycle and reporting

- Direct runtime results still enter through the queue's completion path
  (`Queue.CompleteApplied`, wired in `internal/execplane/runtime_composition.go`);
  the runtime must not write run/step repositories or finalize runs itself.
  This applies uniformly across `internal/pipelinedispatch`'s `K8sBackend`,
  `DockerBackend`, and `BaremetalBackend`: they wrap
  `internal/directruntime.Runtime` (docker and baremetal, through
  `pipelinedriver.Driver`) or `internal/k8sruntime/pipeline.Runtime` (k8s,
  which calls `k8slauncher` directly), whose `ReportResult` callback
  is the only path into the queue. Gate side effects (metrics, events) on the
  `applied` result, so a duplicate or stale report does not repeat them.
- The runtime is the only judge of whether a running step still exists
  ([pipelines-queue](../../architecture/components.md#pipelines-queue)): never
  add a lease, grace period or age limit elsewhere as a backstop. A pipeline
  driver's `Recover` re-attaches to one attempt, the one the queue asks for
  through `Resume`, by its runtime key. It never lists what is there and
  adopts it: installations can share a Docker daemon or a namespace. "Could
  not look" is an error to try again, never "gone". A workload whose run is
  no longer running is not picked up.
- The runtime is the only place that remembers a canceled step
  ([pipelines-queue](../../architecture/components.md#pipelines-queue)):
  never add a record of canceled runs, or a lock around `Dispatch` and
  `CancelRun`, in the queue or a backend.
- The runtime's record of a step is the only one
  ([pipelines-queue](../../architecture/components.md#pipelines-queue)): a
  driver or the K8s launcher is given what it needs in each call and never
  keeps its own map of the same steps.
- Notebook and serving local drivers' `Recover` is called once, right after
  construction in `internal/execplane/runtime_composition.go`. Without it a
  restart leaves records `running` for workloads that died meanwhile.
- A process on the host never writes to a pipe held by the server: once the
  server is gone, its next write kills it. It writes to a file and the server
  follows that file (`internal/processlog`, on `freader.TailReader`), which
  reads to the end before the process counts as over. A baremetal step's
  agent writes masked lines with their time and stream (`agent.LogFile`) to
  `OutputDir/work/.results/<runtimeKey>.log`, and `directruntime.Runtime`
  stores them and keeps its read offset beside the file, so a step that runs
  through a server restart keeps its result and its whole log. A batch stored
  right before the server is killed can appear twice. Accepted
  limits: docker and k8s steps, services and notebooks are not followed again
  after a restart, and lines they print faster than the server stores them
  can be missing from the stored log. A step's result does not depend on it.
- `Recover` returns work that ended while the server was down like work that
  still runs, so its result is collected. It never drops it as "not running".
- The runtime is the only owner of a step's time limit
  ([pipelines-queue](../../architecture/components.md#pipelines-queue)): never
  add a second timer elsewhere as a backstop. The queue derives the deadline
  from the attempt's start time, also when it hands the step over after a
  restart, so nothing else stores it. A step that ended while the server was
  down is recovered without a deadline: its own result counts.
- On baremetal provisr is the only one that stops a process: SIGTERM to the
  group, then SIGKILL to the group if the process it started is still there
  when the grace period ends. So the process given to it must not end before
  the command it runs: `piper agent exec` waits for the step's command, and a
  shell wrapper uses `exec`. Neither kills anything itself. A process that a
  command leaves behind and that ignores SIGTERM is not stopped.
- `piper agent exec` has one implementation, `internal/execplane/agent_exec.go`.
  It runs in every binary that imports Piper, tests included, before `main`.
- Host files a driver recovers from (PID files, meta sidecars, logs) live in
  a directory owned by the installation — under `server.data_dir` or another
  installation-owned root such as `notebook.notebooks_root` — and the
  composition root passes it in. Never default it to `os.TempDir()` or any
  other host-wide path: `Recover` adopts whatever it finds, so two
  installations (or two test runs) on one host would adopt each other's
  workloads.
- `docker`/`baremetal` direct execution has no external scheduler bounding
  concurrent work on the Piper host (unlike `k8s`, which is bounded by the
  Kubernetes cluster scheduler) — `runtime.docker.concurrency` /
  `runtime.baremetal.concurrency` (default 4) is a required admission gate in
  `internal/directruntime.Runtime`, not an optional tuning knob.
- A pipeline driver gets everything about storage from its caller: the
  input/output roots in `ExecSpec.InputDir`/`OutputDir` (planned by
  the composed step planner, `access.DirectSteps` for baremetal or
  `access.StoreSteps` for docker and k8s; docker and k8s create or mount exactly those
  container paths, baremetal uses the host paths) and the store access in
  `task.Access`, which it delivers only inside the task file. A driver never
  puts store access on argv or in env and never derives a store URL itself
  ([storage](storage.md#configuration-and-reachability)). The store URL in
  `Access` is `runtime.workload_url` + `/store`, which reaches the
  installation's workload listener (`runtime.workload_addr`), never the
  control listener (`server.http_addr`).
- A serving driver gets its model the same way: `ResolvedModel.ModelPlan`
  from the composed model planner — a host folder (`HostDir`,
  `access.HostModels`) for baremetal and docker (docker mounts it read-only
  at `/piper/model`; `servingdriver.Driver.ModelDir` says which path
  `$PIPER_MODEL_DIR` names), a `/store` fetch (`access.FetchModels`)
  (`Fetch`) for k8s, delivered as the `access.json` file of a `piper-*`
  Secret mounted only into the `artifact-download` init container. A
  serving driver never chooses a model path, downloads, or holds store
  configuration itself ([serving](serving.md)).
- `placement` has only a `runtime` field (`internal/manifest.PlacementSpec`), so
  `placement.worker`, `placement.label` and any other unknown key are rejected
  by strict decoding (`manifest.DecodeStrict`, see [manifests](manifests.md)).
  `placement.runtime` may be empty or match the configured `runtime.type`; any
  other value fails before anything is stored or started, in one gate per
  domain owned by the runtime's implementation: pipelines in the backend's
  `ValidatePipeline` (defaults and every step, plus the image a docker/k8s
  step resolves and an allowed k8s namespace), called before a run starts
  and when a template version is submitted; notebooks in
  `notebook.Driver.ValidateSpec` (plus `ValidateNewVolume` on the path that
  provisions a volume); services in `serving.Driver.ValidateSpec`. Dispatch,
  `Start` and `Deploy` do not check it again.

## Kubernetes

- For `k8s`, the configured namespace list is the complete namespace scope
  for creation, recovery, and cancellation — never silently expand it based
  on a workload manifest. It is `runtime.namespaces` in the server YAML and
  `Config.Runtime.K8s.Namespaces` (`runtime.k8s.namespaces`) in the library
  config; `Config.Validate` requires it to be non-empty. Docker and baremetal
  have no namespace concept.
- Delete K8s Jobs only through `k8slauncher`'s `deleteJobAndDependents`
  (`PropagationPolicy: Background`). The API server's default for `batch/v1`
  Jobs is `OrphanDependents`: an empty `DeleteOptions` leaves the Pods running
  and strips their ownerReferences. `kubectl delete job` hides this because it
  sends `--cascade=background`, so reproduce with the client, not kubectl.
- Open a K8s pod log stream only once a container is running or terminated
  (`streamJobLogs` checks `containerStarted`). A follow stream opened on a
  just-created pod can succeed with an empty body and end at once, which
  drops every log line of a short Job.

## Docker

- Every docker driver (pipeline, notebook, serving) calls
  `internal/docker.EnsureImage` before `ContainerCreate`: a missing image is
  pulled, as kubelet does for k8s. Without it a fresh install fails with
  "No such image" on the default notebook image.
- Docker step containers must override the image `ENTRYPOINT` (as the K8s
  launcher does with `Command`); otherwise an image with its own entrypoint
  receives the agent path as an argument and exits.
- Docker step containers mount no host directory except the read-only piper
  binary. The task file is copied in before start and the result file copied
  out after exit (`CopyToContainer`/`CopyFromContainer`, `CopyUIDGID`), so a
  step image running as a non-root user (jovyan, uid 1000) works on a Linux
  daemon, where a bind mount keeps host ownership and a server-owned
  directory is not writable by the image user — Docker Desktop hides this.
  Outputs leave only through the artifact store, as with k8s's emptyDir.
  The docker notebook driver, which must bind-mount the work dir, makes it
  0777 instead and starts the server under `umask 0000`: files the notebook
  creates there are owned by the image user, and without the umask the
  server's uid could not delete the volume (Jupyter creates
  `.ipynb_checkpoints` on every save). Verify this on Linux with the tests
  run as a non-root user, as on CI — run as root, they delete anything.
