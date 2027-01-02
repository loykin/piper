# Runtime Drivers (k8s / docker / baremetal)

> Read this when: changing any pipeline, notebook, serving or TensorBoard driver, or anything that talks to the K8s API, the Docker daemon or a subprocess.
> Parent: [components.md#contract-runtime-driver](../../architecture/components.md#contract-runtime-driver)

Rules shared by every direct-runtime driver. Domain-specific rules are in [pipelines](pipelines.md), [notebooks](notebooks.md) and [serving](serving.md); why the runtime is in-process is in [the execution model](../../architecture/execution-model.md).

## One runtime, chosen once

- Each installation runs one runtime. `internal/execplane/runtime_composition.go`
  picks every runtime-specific implementation once: the pipeline backend
  (which is also the pipeline gate, `pipeline.RuntimeValidator`), the
  notebook and serving drivers (for docker and baremetal: the local driver
  with a `hostserver` engine and the backend that starts on it), the workload access strategies
  (`composeAccess`), the runtime defaults (`RuntimeConfig.withDefaults`:
  k8s Job TTL 24h, runner image of the server's own version (`runner_image.go`) with
  `IfNotPresent`, docker/baremetal concurrency 4) and what the settings API
  reports (`composeRuntimeSettings`). A difference between runtimes is a
  method or value on the owner's interface that each implementation
  provides (`ValidateSpec`, `ValidatePipeline`, `FolderPath`, `DirectSteps` vs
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
  (`Queue.CompleteRecording`, wired in `internal/execplane/runtime_composition.go`);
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
- A long-running server on the Piper host has one lifecycle, `internal/hostserver`,
  for notebooks and services alike. `Runtime` alone judges its state: start, wait
  until it answers, exit, stop, find again after a restart. An `Engine` (`docker`,
  `process`) is how the host runs it and is the only one that calls the Docker
  daemon or provisr for it; every engine passes `enginetest.RunContract`. A local
  driver and its backend add only what to run: a `Server`, and a `Launch` whose
  `Run` hands container options or a process to the engine. Neither the runtime nor
  an engine knows which kind it runs; a rule that only one kind needs belongs to
  its driver. A backend that watches or stops a workload itself fails `make lint`
  (`scripts/check-host-servers.sh`).
- An engine keeps the whole `hostserver.Server` with the workload (the container's
  labels, the process's meta file), under a name that is the project and the name,
  not cut. `Server.Deployment` is part of it: a stop is of that one alone, and every report names
  it; a notebook and a TensorBoard have one at a time and leave it empty. `Engine.Stop` returns when nothing of the server is left but its log, and
  one that is gone already is a success.
- An error of the Docker daemon says that it could not be asked, never that a container
  ended, stopped or left no result. Only "not found" is an answer. Ask through
  `docker.Ask`, `WaitExit`, `StopContainer` and `RemoveContainer`, which steps, notebooks
  and services share, and never drop the error of a stop.
- A step whose driver cannot stop it is not over: `directruntime` asks again and reports it
  only then, because a next attempt writes to the same outputs. A user's cancel is recorded
  at once and stops the step once; if that fails, the event `run.cancel_remote_failed` says so.
- `hostserver` gives a server's name free only when its stop has returned, also when the
  server is seen to exit before, because an engine stops by name. For the same reason it
  does not ask the engine to stop a server that is not active; so an engine's `Run` that
  fails must leave nothing running.
- A port of the host is one server's from `Runtime.Start` to its end, whether it listens
  or not: a server that loads for a minute is otherwise answered for by another one. So
  `Start` gives out the port in the same step as the name. A server without one gets a port
  of the runtime's range that no active server has and that is free on the IPv4 wildcard,
  IPv4 loopback and IPv6 wildcard (`portFree`; on macOS a loopback-only probe succeeds while
  a wildcard listener holds the port). One that names a port another server has is refused.
  A driver passes the range and takes the port from the `Server` it gets back
  ([service-port](../../design/service-port.md)).
- A step's time limit is its command's. Reading the result after the exit does not count.
- Notebook and serving local drivers' `Recover` is called once, right after
  construction in `internal/execplane/runtime_composition.go`. Without it a
  restart leaves records `running` for workloads that died meanwhile. A process
  that is gone ends `stopped` with `history.ReasonLost`; only services are started
  again ([serving](serving.md#drivers)). It finds
  only what the runtime has, so a start must reach the runtime at once
  ([execution model](../../architecture/execution-model.md)).
- A process on the host never writes to a pipe held by the server: once the
  server is gone, its next write kills it. It writes to a file.
- Never copy a workload's log: `Driver.Logs` reads what the runtime keeps, when
  somebody looks. A runtime has one reader (`k8smanifest.ReadPodLog`,
  `docker.ReadLogs`, `processlog.Read`), which passes `logtest.RunContract`; a
  driver only finds the workload. It finds a step by its attempt's runtime key,
  so a step from before a restart needs nothing picked up. How long a log lives
  is the kubelet's and the Docker daemon's setting; Piper does not override it.
- The driver of a service or notebook server masks the lines it reads
  (`workloadlog.Masked`): on k8s with the values in the workload's Secret and
  arguments, elsewhere with the row's `options.env` resolved again. If the values
  cannot be told, no line is shown. Only a credential's value is hidden:
  `credential.Store.ResolveEnv` returns nothing else, and a plain `options.env`
  value (`LOG_LEVEL=info`) stays readable.
- A step's log has one writer, its agent (`agent.StepLog`), on every runtime. It
  masks each line, prints it, and writes it with its time and stream to
  `objectkey.StepLog` under its output root. When the command has ended it uploads
  the file, before it delivers the result, and removes it. A log that cannot be
  stored does not fail the step. On docker and k8s the printed lines are the live
  log; on baremetal the file is, and nothing reads the agent's output.
- In a container a stop signals only PID 1, the agent, which passes it on to the
  step's command (`signalOthers`); otherwise the command runs until the whole
  container is killed, and its log is not stored.
- On baremetal `hostserver`'s process engine limits the file of a service or notebook
  server: the process appends to it, and `processlog.KeepUnderLimit` moves the
  whole lines of its last 10 MB to `<file>.1` whenever it is larger, while Piper
  runs and when it recovers the process. A start empties the log
  (`processlog.Reset`), a delete removes it (`Driver.RemoveLog`). The cursor is an
  offset in the current file, negative in `<file>.1`, and a file shorter than it
  is read from its start. Accepted limit: a viewer that follows across a cut can
  miss the lines written right before it; reading again shows them.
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
- `internal/folderserver` runs a program over a stored folder: a model for serving, event
  files for a TensorBoard.
  Its drivers do not know which component they work for. Each component makes its own
  instance in `runtime_composition.go`, with the values that keep its servers apart:
  on K8s the workload label (also the container's name), the object names and the
  prefix of the access Secret; on docker the kind of the engine; on baremetal its
  directory; on both hosts the port range. Never compare the kind inside a driver.
- Such a driver gets its folder the same way: `Spec.Folder`
  from the composed folder planner — a host folder (`HostDir`,
  `access.HostFolders`) for baremetal and docker (docker mounts it read-only
  at `Spec.MountPath`; `host.Backend.FolderPath` says which path the program is told
  in the variable `Spec.FolderEnv`), a `/store` fetch (`access.FetchFolders`)
  (`Fetch`) for k8s, delivered as the `access.json` file of a `piper-*`
  Secret mounted only into the `artifact-download` init container. A
  driver never chooses the path, downloads, or holds store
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
  provisions a volume); services and TensorBoards in `folderserver.Driver.ValidateSpec`. Dispatch,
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

## Launch scripts and the work directory

- What must run before a long-running program runs in one shell with it:
  `process.LaunchArgs`, for notebooks, services and TensorBoards. The commands are the
  parameters of the script. Don't write a word of a manifest into the script itself: on
  K8s a credential stands in it as `$(NAME)`, which the kubelet replaces later, so quoting
  it in Piper protects nothing.
- A process without a directory of its own gets one from `hostserver/process.Engine`,
  `<project>__<name>/` beside its PID file, empty at each start and deleted when the
  engine ends what it keeps of the server. Don't keep anything in it for the next start,
  and don't let a program start in Piper's own directory.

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
