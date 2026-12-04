# Runtime Drivers (k8s / docker / baremetal)

> Read this when: changing any pipeline, notebook or serving driver, or anything that talks to the K8s API, the Docker daemon or a subprocess.

Rules shared by every direct-runtime driver. Domain-specific rules are in [pipelines](pipelines.md), [notebooks](notebooks.md) and [serving](serving.md); why the runtime is in-process is in [the execution model](../../architecture/execution-model.md).

## Lifecycle and reporting

- Direct runtime results still enter through `Queue.Complete`; the runtime must
  not write run/step repositories or finalize runs itself. This applies
  uniformly across `internal/pipelinedispatch`'s `K8sBackend`, `DockerBackend`,
  and `BaremetalBackend` — all three wrap a driver-agnostic
  `internal/directruntime.Runtime` (docker/baremetal) or
  `internal/k8sruntime/pipeline.Runtime` (k8s) whose `ReportResult`/`Complete`
  callback is the only path into the queue.
- Every local (docker/baremetal) driver that implements `Recover` must have
  it called once right after construction (`internal/app/runtime_composition.go`); it is
  what k8s's `Observe` does for k8s. Without it a restart leaves records
  `running` for workloads that died meanwhile.
- `docker`/`baremetal` direct execution has no external scheduler bounding
  concurrent work on the Piper host (unlike `k8s`, which is bounded by the
  Kubernetes cluster scheduler) — `runtime.docker.concurrency` /
  `runtime.baremetal.concurrency` (default 4) is a required admission gate in
  `internal/directruntime.Runtime`, not an optional tuning knob.
- `placement.worker` and `placement.label` are invalid for all three direct
  runtimes (enforced by the shared `pipelinedispatch.validateDirectPlacement`
  helper). `placement.runtime` may be empty or match the configured
  `runtime.type`; any other value must fail before dispatch. Notebook and
  serving's direct-runtime drivers (docker/baremetal and K8s, both domains)
  enforce the exact same rule via `notebook.ValidateDirectPlacement` /
  `serving.ValidateDirectPlacement` — same shape as the
  pipeline helper, just simpler since Notebook/ModelService have one
  placement per workload rather than per-step.

## Kubernetes

- For `k8s`, the configured `runtime.namespaces` list is the complete namespace
  scope for creation, recovery, and cancellation — never silently expand it
  based on a workload manifest. Docker and baremetal have no namespace concept.
- Delete K8s Jobs only through `k8slauncher`'s `deleteJobAndDependents`
  (`PropagationPolicy: Background`). The API server's default for `batch/v1`
  Jobs is `OrphanDependents`: an empty `DeleteOptions` leaves the Pods running
  and strips their ownerReferences. `kubectl delete job` hides this because it
  sends `--cascade=background`, so reproduce with the client, not kubectl.
- Open a K8s pod log stream only once a container is running or terminated
  (`streamJobLogs` checks `containerStarted`). A follow stream opened on a
  just-created pod can succeed with an empty body and end at once, which
  silently dropped every log line of short Jobs.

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
  Outputs leave only through the artifact store, as with k8s's emptyDir;
  with `storage.disabled` a docker step's outputs are not kept on the host.
  The docker notebook driver, which must bind-mount the work dir, makes it
  0777 instead and starts the server under `umask 0000`: files the notebook
  creates there are owned by the image user, and without the umask the
  server's uid could not delete the volume (Jupyter creates
  `.ipynb_checkpoints` on every save). Verify this on Linux with the tests
  run as a non-root user, as on CI — run as root, they delete anything.
