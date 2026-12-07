# Runtime Drivers (k8s / docker / baremetal)

> Read this when: changing any pipeline, notebook or serving driver, or anything that talks to the K8s API, the Docker daemon or a subprocess.
> Parent: [components.md#contract-runtime-driver](../../architecture/components.md#contract-runtime-driver)

Rules shared by every direct-runtime driver. Domain-specific rules are in [pipelines](pipelines.md), [notebooks](notebooks.md) and [serving](serving.md); why the runtime is in-process is in [the execution model](../../architecture/execution-model.md).

## Lifecycle and reporting

- Direct runtime results still enter through the queue's completion path
  (`Queue.CompleteApplied`, wired in `internal/execplane/runtime_composition.go`);
  the runtime must not write run/step repositories or finalize runs itself.
  This applies uniformly across `internal/pipelinedispatch`'s `K8sBackend`,
  `DockerBackend`, and `BaremetalBackend` — all three wrap a driver-agnostic
  `internal/directruntime.Runtime` (docker/baremetal) or
  `internal/k8sruntime/pipeline.Runtime` (k8s) whose `ReportResult` callback
  is the only path into the queue. Gate side effects (metrics, events) on the
  `applied` result, so a duplicate or stale report does not repeat them.
- Every docker/baremetal driver that implements `Recover` must have it called
  once at startup, before new work is tracked. Notebook and serving local
  drivers are recovered right after construction in
  `internal/execplane/runtime_composition.go`; pipeline docker/baremetal drivers are
  recovered by `directruntime.Runtime.Observe`, which `app.New` starts in a
  goroutine. This is what k8s's `Observe` does for k8s. Without it a restart
  leaves records `running` for workloads that died meanwhile.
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
  `access.Planner.Step`; docker and k8s create or mount exactly those
  container paths, baremetal uses the host paths) and the store access in
  `task.Access`, which it delivers only inside the task file. A driver never
  puts store access on argv or in env and never derives a store URL itself
  ([storage](storage.md#configuration-and-reachability)). The store URL in
  `Access` is `runtime.workload_url` + `/store`, which reaches the
  installation's workload listener (`runtime.workload_addr`), never the
  control listener (`server.http_addr`).
- A serving driver gets its model the same way: `ResolvedModel.ModelPlan`
  from `access.Planner.Model` — a host folder (`HostDir`) for baremetal and
  docker (docker mounts it read-only at `/piper/model`), a `/store` fetch
  (`Fetch`) for k8s, delivered as the `access.json` file of a `piper-*`
  Secret mounted only into the `artifact-download` init container. A
  serving driver never chooses a model path, downloads, or holds store
  configuration itself ([serving](serving.md)).
- `placement` has only a `runtime` field (`internal/manifest.PlacementSpec`), so
  `placement.worker`, `placement.label` and any other unknown key are rejected
  by strict decoding (`manifest.DecodeStrict`, see [manifests](manifests.md)).
  `placement.runtime` may be empty or match the configured `runtime.type`; any
  other value must fail before dispatch. Pipelines check it per step and for
  `defaults` in `pipelinedispatch.validateDirectPlacement`; notebook and
  serving drivers (docker/baremetal and K8s) check it with
  `notebook.ValidateDirectPlacement` / `serving.ValidateDirectPlacement`,
  which have one placement per workload.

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
