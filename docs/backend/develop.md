# Piper — Backend Agent Guide

HTTP handlers and clients must also follow
[`docs/backend/api-conventions.md`](api-conventions.md); the concrete contract
is [`docs/openapi.yaml`](../openapi.yaml).

## Package Layout — Public Facade vs. Server Composition

- The root package `github.com/loykin/piper` is the public embedding API
  only: the configuration types (aliases of `internal/app`'s), `New`, and
  thin `Piper` methods that delegate to `*app.App`. Don't add logic there.
- `internal/app` composes the server: runtimes, background work, HTTP
  routes, metrics and the `/store` group. Tests that need unexported access
  live next to it (`package app`, including the `e2e`-tagged in-process
  suites).
- Black-box suites that drive the built binary, a shipped server config or a
  real cluster (`binary_e2e`, `golden_e2e`, `k8s_e2e`) live in `test/e2e`.
- A new public method is added to `internal/app` and then delegated from the
  root `Piper`; don't put new `internal/*` types in public signatures.

## Execution Model — Direct, In-Process, No Worker Tunnel

Piper owns pipeline, notebook, and serving execution directly and in-process.
There is no remote worker, no gRPC worker tunnel, and no "server vs worker"
role split — a single Piper server is the whole installation for a given
`runtime.type`. (This is unrelated to fed.md §13.4's Home/Member tunnel,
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

## Server-Owned Pipeline Runtime (k8s / docker / baremetal)

- `make test-golden-e2e` runs the user's flow (notebook → editor template →
  run) on each runtime against a server configured as shipped (auth, built-in
  store, `workload_token`, non-root jupyter image). Run it when touching the
  agent, executor, snapshot/template handling, or a runtime driver; the
  narrower e2e suites use trusted mode and root images and miss those paths.
- A stored pipeline is the text the user submitted. When the server must add
  a field (template `metadata.version`, run-time `snapshot_prefix`), edit the
  YAML node tree with `pipeline.EditYAML` — never re-marshal the parsed
  struct for storage, which rewrites the whole document.
- Every local (docker/baremetal) driver that implements `Recover` must have
  it called once right after construction (`internal/app/runtime_composition.go`); it is
  what k8s's `Observe` does for k8s. Without it a restart leaves records
  `running` for workloads that died meanwhile.

- The three runtimes differ only in **providing the environment** (a container
  from the step image, or the baremetal host). Step execution is the same
  agent code everywhere: fetch source → `run.prepare` → `run.command` →
  collect outputs, with the `PIPER_SCRIPT_PATH` / `PIPER_INPUT_DIR` /
  `PIPER_OUTPUT_DIR` / `PIPER_PARAMS_FILE` / `PIPER_PARAM_<name>` contract.
  The executor knows nothing about Python, venvs, papermill, pip, or uv —
  notebook and script steps are editor templates that expand into visible
  `prepare`/`command` text (`docs/pipeline-execution-templates.md`). Don't add
  tool-specific branches or auto-install steps to the agent; add or change a
  template instead.

- `runtime.type: k8s|docker|baremetal` moves **pipeline** Job/container/process
  lifecycle ownership into the Piper server.
- Direct runtime results still enter through `Queue.Complete`; the runtime must
  not write run/step repositories or finalize runs itself. This applies
  uniformly across `internal/pipelinedispatch`'s `K8sBackend`, `DockerBackend`,
  and `BaremetalBackend` — all three wrap a driver-agnostic
  `internal/directruntime.Runtime` (docker/baremetal) or
  `internal/k8sruntime/pipeline.Runtime` (k8s) whose `ReportResult`/`Complete`
  callback is the only path into the queue.
- For `k8s`, the configured `runtime.namespaces` list is the complete namespace
  scope for creation, recovery, and cancellation — never silently expand it
  based on a workload manifest. Docker and baremetal have no namespace concept.
- Delete K8s Jobs only through `k8slauncher`'s `deleteJobAndDependents`
  (`PropagationPolicy: Background`). The API server's default for `batch/v1`
  Jobs is `OrphanDependents`: an empty `DeleteOptions` leaves the Pods running
  and strips their ownerReferences. `kubectl delete job` hides this because it
  sends `--cascade=background`, so reproduce with the client, not kubectl.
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
- Open a K8s pod log stream only once a container is running or terminated
  (`streamJobLogs` checks `containerStarted`). A follow stream opened on a
  just-created pod can succeed with an empty body and end at once, which
  silently dropped every log line of short Jobs.
- `notebook.Manager.Delete` stops every notebook that isn't already
  `stopped` — a `failed` or `starting` K8s notebook still has a StatefulSet
  whose Pod crash-loops and pins its PVC until scaled down — then calls
  `Driver.Remove` so no runtime object outlives the record. On K8s this is
  ownerReference-based, like Kubeflow's Notebook CR but without a CRD: the
  Service is owned by the StatefulSet, and deleting the StatefulSet
  (background propagation) takes the Pod and Service with it. Stop only
  scales to zero; the PVC is never owned by the workload and survives as a
  released volume.
- Notebook history (`notebook_history`, "Server History" in the UI) holds
  one row per finished run. `Repository.FinishRun` writes it in the same
  transaction that moves the notebook from a live status to `stopped` or
  `failed`, guarded by the current status, so an end reported twice (Delete's
  stop racing the driver's own report) is recorded once. Every path that ends
  a run goes through it: driver reports via `StatusSink` (which skips its
  full-row `Update` for these, since that write could put a live status back
  after a concurrent `FinishRun`), start failures in `Manager`, and Delete of
  a live notebook. `StartRun` (restart) records nothing and stamps
  `started_at`, which becomes the row's `deployed_at`; `Repository.Delete`
  records nothing. A run has one row: when the runtime revives it on its own
  (K8s restarting a crashed container, `failed` → `starting` → `failed`, no
  `StartRun`), the next `FinishRun` updates the row with the same
  `deployed_at` to the latest end instead of inserting another.
  Serving history still archives on redeploy and delete only. Stopping a
  service that is already `failed` cleans up the runtime object but keeps
  `failed` and its reason, so the history row Delete archives is the real
  outcome, not an ordinary stop.
- Notebook executions (`pkg/notebook/execution`, "MCP Executions" in the UI)
  exist for AI clients: they are created only by the MCP tools
  `piper_execute_notebook` / `piper_execute_cell`, which check the member
  role themselves because the MCP endpoint admits viewers for its read
  tools. REST has no create route — it lists, approves, denies and cancels.
- `placement.worker` and `placement.label` are invalid for all three direct
  runtimes (enforced by the shared `pipelinedispatch.validateDirectPlacement`
  helper). `placement.runtime` may be empty or match the configured
  `runtime.type`; any other value must fail before dispatch. Notebook and
  serving's direct-runtime drivers (docker/baremetal and K8s, both domains)
  enforce the exact same rule via `notebook.ValidateDirectPlacement` /
  `serving.ValidateDirectPlacement` (fed.md §13.6) — same shape as the
  pipeline helper, just simpler since Notebook/ModelService have one
  placement per workload rather than per-step.
- Storage reachability differs by runtime: Kubernetes Job pods and Docker
  containers cannot reach the host's local filesystem directly, so when
  Piper's built-in file store is used, `runtime.workload_url`
  (`runtime.docker.workload_url` for Docker) is the private HTTP endpoint base
  given to the workload instead of a raw `file://` path. Baremetal
  subprocesses share the host filesystem directly and need no such rewrite —
  `runtime.baremetal` has no `workload_url` field.
- `docker`/`baremetal` direct execution has no external scheduler bounding
  concurrent work on the Piper host (unlike `k8s`, which is bounded by the
  Kubernetes cluster scheduler) — `runtime.docker.concurrency` /
  `runtime.baremetal.concurrency` (default 4) is a required admission gate in
  `internal/directruntime.Runtime`, not an optional tuning knob.
- Notebook has the same `docker`/`baremetal` direct-runtime treatment as
  pipeline: `pkg/notebook/dispatch/localdriver.Driver` implements
  `notebook.Driver` directly against `pkg/notebook/notebookdriver`'s
  docker/process backends, selected in `internal/app/piper.go` by the same
  `cfg.Runtime.Type` switch used for pipeline dispatch. `notebook.Manager`
  never trusts `Driver.Start`'s returned status — it only persists status
  changes reported later through a callback (`localdriver.Config.ReportStatus`
  → `Manager.UpdateStatus`, carrying a `notebook.StatusReport`), so `localdriver.Driver.Start` must return fast
  with placeholder connection info and report the real outcome asynchronously
  from a background goroutine.
- Notebook runtimes differ only in providing the environment. Every driver
  launches Jupyter with a per-start token that Piper's proxy injects
  (baremetal included — its port is reachable from the host). A status write
  always carries its reason (`Repository.SetStatus(…, status, reason)`,
  `StatusReport.Reason`): the driver's failure message is stored on the
  record and replaced by the next status, and the UI only displays it. The
  container image is read from the stored manifest (`notebook.ManifestImage`),
  never stored separately. Runtime limits that can reject a spec (k8s
  `runtime.namespaces`) are checked through `Driver.ValidateSpec` before
  Manager creates any record, so the API answers 400 instead of leaving a
  failed notebook; the settings API exposes `runtime.namespaces` so forms
  default to the server's value.
- Serving status writes carry a reason the same way
  (`Repository.SetStatus/SetStatusEndpoint(…, status, reason, …)`,
  `services.reason` / `service_history.reason`): a deploy error, the local
  driver's health-check timeout or the last output line before the process or
  container exited (`localdriver.tailSink`), and on K8s the crash-looping
  container's waiting reason plus last termination message.
- Notebook and ModelService names are validated, never sanitized, with
  `manifest.ValidateWorkloadName` (an RFC 1123 DNS label): they become
  container, StatefulSet and Deployment names and the proxy base URL, and
  sanitizing mapped distinct names onto one runtime object.
- The browser proxy group (`internal/app/serve.go` `proxyAPI`) only guarantees
  ProjectRoleViewer. The notebook proxy requires ProjectRoleMember on its own
  route — JupyterLab kernels and terminals execute code — so check the role a
  proxied workload actually needs when adding one there.
- `serving.Manager` validates a ModelService (manifest, placement, and the
  effective runtime's image/namespace rules via `ValidateForRuntime`) before
  writing any row or stopping the running version, so a rejected redeploy
  answers 400 and leaves the current service untouched. Manager alone marks
  a deployment failed; callers must not.
- Artifact storage is configured in exactly one place, the server config's
  `storage:` block. The removed live-edit path's `<data_dir>/storage.yaml` is
  not read; if one is present, startup fails with a message to move it
  (`refuseLegacyStorageFile`), because ignoring it silently would switch the
  backend under an installation that relied on it.
- A step using `$PIPER_SCRIPT_PATH` needs `run.path` or a fetched source
  (`validateScriptPathUse`); the executor exports it only then.
- `ClaimOneShotRun` disables a once/immediate schedule and stamps
  `last_run_at`; `next_run_at` keeps the requested time ("Scheduled At").
- Template-based execution — Run, Deploy and Sweep — goes through
  `pkg/template`'s endpoints, which apply `rewriteLocalSources` (snapshot
  sources) and the storage-backend check. Never send a template's stored
  `yaml` to the generic run/sweep APIs; it still names the editor's local
  workspace and every step fails to find its files.
- Serving has the same `docker`/`baremetal` direct-runtime treatment:
  `pkg/serving/dispatch/localdriver.Driver` implements `serving.Driver`
  directly against `pkg/serving/servingdriver`'s docker/process backends,
  selected the same way in `internal/app/piper.go`. `serving.Manager.Deploy` is fully
  synchronous: it writes the row as `starting` *before* `Driver.Deploy`, so a
  status the runtime reports while Deploy is still running (a process that
  exits at once, a K8s Deployment the observer already lists) has a row to
  land on, then records only the runtime fields Deploy returned
  (`Repository.SetRuntime` — endpoint, namespace, pid, runtime_id, never
  status); a `Driver.Deploy` error marks the row `failed`. So
  `localdriver.Driver.Deploy` itself must return fast with `status=starting`
  and only report `running`/`failed` asynchronously once a background health
  check (`process.WaitReady` against `spec.run.health_path`) resolves, with a
  `failService`/`exitAs` override so a health-check failure reports `failed`
  (not the runtime's raw exit status) once the stopped process/container's
  own exit callback eventually fires.
  `localdriver.Driver.ArtifactTarget()` returns `artifact.TargetLocal`, so
  Piper's existing artifact resolver (`service_api.go`) fully resolves the
  model to a local host path *before* `Deploy` is ever called — s3/http(s)
  downloads happen there, not in this driver. Direct-mode Docker serving
  bind-mounts that resolved directory read-only at `/piper/model` and sets
  `PIPER_MODEL_DIR` to the container path; a host path in an environment
  variable alone is not reachable from inside the container.
- Notebook additionally has a K8s direct-runtime path:
  `pkg/notebook/dispatch/localdriver/k8s.Driver` implements `notebook.Driver`
  directly against `kubernetes.Interface` (StatefulSet + PVC + headless
  Service), selected by the same `cfg.Runtime.Type` switch. It is a
  *separate* package from the docker/process `localdriver`, not a third case
  in it — K8s notebooks need a fundamentally different lifecycle (StatefulSet
  + PVC + polling-based readiness) than the docker/process backends' shared
  low-level `notebookdriver.Driver` interface models, so there is no common
  low-level type to switch on. `Start` returns fast with `status=starting`;
  the real `running`/`failed` transition is detected by a long-running
  `Observe` background goroutine (started once at `New`, independent of any
  connection lifecycle) that polls StatefulSet readiness and reports through
  the same `ReportStatus` callback shape the docker/process driver uses.
  `Endpoint` is a plain `http://<svc>.<ns>.svc.cluster.local:8888` URL (no
  `tunnel://` scheme) — this assumes Piper itself has cluster-internal network
  reachability to the target namespaces (e.g. deployed as a pod in the same
  cluster via `runtime.k8s.in_cluster`), which is already a supported
  deployment mode for `runtime.type: k8s`, not a new constraint.
  `pkg/notebook/handler.go`'s `proxyNotebook` always reverse-proxies directly
  to `Endpoint` (mirroring `pkg/serving/proxy.go`) — there is no scheme
  branching, since nothing produces a `tunnel://` endpoint anymore.
  `NotebookVolume.RuntimeID` is left empty here too (same reasoning as
  docker/process) — it can no longer be used to tell a K8s volume apart from
  a local one, since it's empty for every direct-runtime infra type now.

  Template snapshot capture (pipeline-template creation's local-source
  upload, `pkg/template/handler.go`'s `uploadSnapshot`) reads a notebook
  volume's live files through `notebook.WorkspaceReader`
  (`pkg/notebook/workspace.go`), wired per `runtime.type` in `internal/app/piper.go`:
  `LocalWorkspaceReader` (plain host `os.Stat`/`os.Open`) for baremetal/
  docker, and `pkg/notebook/dispatch/localdriver/k8s.WorkspaceReader` for
  K8s — the latter execs into the volume's currently-running notebook pod
  (`remotecommand`, kubectl-exec equivalent; requires the notebook to be
  running, no stopped-notebook fallback), replacing the tunnel-based
  `volume_browser.go` capability the deleted remote K8s worker used to
  provide. The Role granting the `piper-server` ServiceAccount pod exec
  access needs `pods/exec` (`create`) — see `deploy/k8s/rbac.yaml`.

  The **separate** `GET /notebook-volumes/:id/files` volume file browser
  endpoint (`pkg/notebook/handler.go`'s `listVolumeFiles`, used by the
  frontend's local-source file picker) uses the same `WorkspaceReader`, so a
  K8s volume is listed through the running notebook pod rather than treating
  its container path as a host path. Workspace-relative paths are validated
  before either local filesystem access or pod exec, and local reads reject
  symlink escapes outside the volume.
- Serving also has a K8s direct-runtime path:
  `pkg/serving/dispatch/localdriver/k8s.Driver` implements `serving.Driver`
  directly against `kubernetes.Interface` (Deployment + Service), the same
  separate-package split as notebook's for the same reason (K8s serving needs
  a Deployment/Service lifecycle the shared low-level `servingdriver.Driver`
  interface doesn't model). Unlike docker/baremetal serving direct-runtime
  (`ArtifactTarget=TargetLocal`, model pre-resolved to a local path before
  `Deploy` runs), a K8s pod cannot reach Piper's local filesystem — this
  driver returns `artifact.TargetRemote` and, when the model comes from a
  stored artifact (`art.ArtifactKey` set), delivers it via an artifact Secret
  (`storage-url`/`storage-token`/`artifact-key`) plus an `artifact-download`
  init container (`/piper internal artifact-download`, reusing
  `cfg.Runtime.K8s.PipelineRunnerImage` as the fetcher image — same binary
  Pipeline's K8s runtime already uses for runner pods, no new config field)
  that populates an `EmptyDir` volume mounted into the serving container.
  Because Piper's own storage URL/token are only resolved partway through
  `piper.New` (after the driver is constructed), the driver exposes a
  `WithStorage(url, token string)` setter called once resolution completes.
  `Endpoint` is a plain `http://<name>.<ns>.svc.cluster.local:<port>` URL;
  `pkg/serving/proxy.go` reverse-proxies directly to whatever URL is stored,
  so no scheme-branching was ever needed on the serving side.
  Same constraint the docker/baremetal serving driver has — `Deploy` returns
  fast with `status=starting`, and the real `running`/`failed` transition is
  detected by the same kind of long-running `Observe` background goroutine
  notebook's K8s driver uses. A Deployment whose row is missing is skipped
  for that tick only (its last status is forgotten so the next tick reports
  again), never remembered as an orphan: a delete and redeploy reuses the
  name.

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

## `run.command` Execution — No Shell

`pkg/pipeline/executor/command.go`'s `CommandExecutor` runs `step.run.command`
via `exec.Command(step.Run.Command[0], step.Run.Command[1:]...)` directly —
there is no shell in between. Redirection (`>`, `>>`), pipes (`|`), and
control operators (`&&`, `;`) are only interpreted if the step's own command
list *is* a shell invocation: `command: ["sh", "-c", "echo hi > out.txt"]`,
not `command: ["echo", "hi", ">", "out.txt"]` (the latter passes `>` and
`out.txt` to `echo` as literal arguments — every `outputs:`-writing example
under `examples/` wraps its command in `sh -c` for exactly this reason).
This silently "succeeds" (exit 0, nothing written) rather than erroring, so
it only surfaces later as a missing-file `uploadOutputs` failure — see the
hint text `pkg/pipeline/worker/agent/runner.go`'s `uploadOutputs` adds to
that error. `outputs[].path` itself is always relative to the step's own
output directory (`stepOutputDir`, distinct per step), not the pipeline's
`OutputDir` root or the previous step's directory.

## Workspace vs. Artifact Repository (fed.md §13.6)

Two distinct, independently-lifecycled things live under `OutputDir`, and
code that reads or cleans up local files must be deliberate about which one
it means:

- **Workspace** (`OutputDir/<runID>/<step>/`): the ephemeral directory a
  step's own process/container writes to while running. Tied to the run's
  lifecycle — cleaned up by `runTTL` (via `deleteRunWorkspace`, called from
  `deleteRunWithArtifacts`/`deleteRunsWithArtifacts`) or by the orphan sweep
  (`cleanupOrphanArtifacts`, which now always runs regardless of whether a
  Store is configured — it used to no-op whenever any Store existed, which
  silently leaked every run's workspace directory forever under the default
  config).
- **Artifact repository** (`p.store`, a `storage.Store` — `LocalStore`
  rooted at `OutputDir/store` by default, or S3/HTTP/cloud when configured):
  the durable, keyed (`{runID}/{step}/{artifactName}/…`) copy that
  `uploadOutputs` (`pkg/pipeline/worker/agent/runner.go`) writes after each
  step completes, for every runtime including baremetal. Cleaned up by
  `artifactTTL` (via `deleteArtifactsFromStore`) — independently of
  `runTTL`, so an expired artifact doesn't have to take the run record with
  it, and vice versa.

`piperArtifactResolver.Resolve`'s `TargetLocal` case (`resolveLocal`) is the
one place that reads a local artifact back out, and it must prefer the
repository over the workspace whenever a `Store` exists:

- `Store` is a `*storage.LocalStore`: read directly from `store.Root()` —
  same host, same disk, no copy needed.
- `Store` is remote (S3/HTTP/cloud): stage a local copy once, under
  `OutputDir/artifact-cache/…` (`artifactCacheDirName`), and reuse it on
  later resolutions instead of re-downloading. This is required, not an
  optimization: `pkg/pipeline/worker/agent.Runner` sets `cleanWorkdir=true`
  whenever the store isn't a `LocalStore` and deletes the step's workspace
  copy right after upload — so for a remote store, the workspace is *already
  gone* by the time anything resolves `TargetLocal` later (e.g. a baremetal
  or Docker `ModelService` deploying `from_artifact`, since that driver's
  `ArtifactTarget()` is unconditionally `TargetLocal`). Reading from the
  workspace in this case doesn't just risk a stale copy, it fails outright.
- No `Store` at all: only the workspace copy exists — read from there, same
  as before this distinction existed.

Because the repository can live inside `OutputDir` (the default `store`
subdirectory) and the cache directory always does, both must be excluded
from `cleanupOrphanArtifacts`'s run-ID sweep — `Piper.cleanupOrphanArtifacts`
computes the `LocalStore` exclusion dynamically via `filepath.Rel` (it isn't
always literally named `store`; a custom `storage.url` can point anywhere
under `OutputDir`), always excludes `artifactCacheDirName` and `.results`
(the fixed bookkeeping dir the baremetal driver writes task/result JSON to
— see `pkg/pipeline/pipelinedriver/baremetal.Start`), and
dynamically excludes `runtime.baremetal.meta_dir` when it's nested under
`OutputDir`.

**`OutputDir` is always resolved to an absolute path in `New()`**, right
after the config default is applied — a real local QA pass (fed.md §14)
found that leaving it relative (`./piper-data`, the documented default)
broke this in two ways: `filepath.Rel` against a relative base and
`storage.NewLocal`'s always-absolute `Root()` errors out, which the
exclusion logic silently swallowed and let the sweep delete the store
itself; and Docker's bind-mount source must be absolute outright, so
`runtime.type: docker` couldn't even start a container (docker steps no
longer mount `OutputDir`, but the rule stands). Don't reintroduce a
relative-`OutputDir` code path anywhere downstream — rely on the
already-absolute `cfg.OutputDir` instead of re-deriving or re-validating it.

## `storage.Store.List` — Delimiter-Scoped Listing

`List(ctx, prefix, delimiter string) ([]ObjectInfo, error)` supports two
distinct modes, and callers must pick the right one deliberately:

- **`delimiter == ""`** — fully recursive, exactly the old pre-delimiter
  behavior. Use this for anything that needs every key under a prefix in one
  call: artifact download/cleanup (`internal/app/artifacts.go`), viewer file resolution
  (`pkg/viewer/manager.go`), template snapshot rollback
  (`pkg/template/handler.go`).
- **`delimiter != ""`** (in practice always `"/"`) — one level only, S3
  `ListObjectsV2` `Delimiter` semantics (the same convention the AWS/MinIO/
  GCS/Azure consoles use to render a folder tree from a flat key namespace).
  Keys deeper than one segment past `prefix` collapse into a single
  `ObjectInfo{IsDir: true}` per immediate subfolder; drill in by calling
  `List` again with that entry's `Key` as the new `prefix`. Reference:
  `internal/app/storage_admin.go`'s `ListStorageObjects` (folder browsing for Uploaded
  Objects) and `frontend/src/pages/system/StoragePage.tsx` for the UI side.

All 5 backends (`S3Store`, `CloudStore` for GCS/Azure, `LocalStore`,
`HTTPStore`, `MemStore`) implement both modes natively — S3 and
`gocloud.dev/blob` (GCS/Azure) already had first-class delimiter primitives
sitting unused before this; `LocalStore` swaps a recursive `filepath.Walk`
for a one-level `os.ReadDir` when a delimiter is set, since the filesystem
already is a real tree. `HTTPStore`'s wire protocol (`GET {baseURL}/?prefix=
&list=1&delimiter=`) carries the full `[]ObjectInfo` (including `IsDir`) as
JSON now, not the old bare `[]string`.

Adding a new `Store` implementation must implement both modes — don't ship
one that only does recursive listing and silently ignores `delimiter`.

## Manifest Rules

"Manifest" refers to the shared YAML kind envelope that `Pipeline`,
`Notebook`, and `ModelService` all embed — not a single unrelated concept:

- `pkg/manifest.TypeMeta` (`apiVersion`, `kind`) and `ObjectMeta` (`name`,
  `version`, `project_id`, `labels`, `description`, `tags`) are embedded by
  `pkg/pipeline.Pipeline`, `pkg/notebook.Notebook`, and
  `pkg/serving.ModelService`. Every accepted manifest uses `apiVersion: piper/v1` and
  exactly one of `kind: Pipeline`, `kind: Notebook`, or
  `kind: ModelService`. Missing, partial, or mismatched envelopes are rejected;
  legacy envelope-less records must be migrated instead of silently accepted.
- Shared `pkg/manifest.DriverSpec` (placement + per-runtime `k8s`/`docker`/
  `process` sub-specs) and `ResourceSpec` (cpu/memory/gpu) back
  `spec.driver` on all three kinds. Canonical `PlacementSpec` contains only
  `runtime`; strict API parsing rejects the removed `worker` and `label`
  fields. Stored manifests from before this change can still carry those
  fields in their saved YAML text (Pipeline templates, Notebook records,
  ModelService records) —
  `internal/manifestmigrate` (`piper manifest migrate [--apply]`, fed.md
  §13.6) scans and cleans those up. Notebook/ModelService are rewritten in
  place; Pipeline templates get a new version with the field removed rather
  than a mutated old version, since template versions are otherwise
  immutable everywhere else in the codebase.
- Fields actually enforced by each kind's `Validate()`:
  - Pipeline: `metadata.name` required; ≥1 step; unique step names;
    `depends_on` must reference known steps; each `driver.placement.runtime`
    must be `""`/`baremetal`/`docker`/`k8s`; `docker` requires
    `driver.docker.image`; `k8s` requires `driver.k8s.image` and
    `driver.k8s.namespace`.
  - Notebook: `metadata.name` plus the same runtime/image/namespace rules,
    with `k8s` additionally
    requires `spec.volume.size`. An empty `driver.placement.runtime` is
    allowed — it means "use whatever runtime this Piper installation is
    configured with," resolved at dispatch time, not "pick among candidates"
    (there is only ever one candidate: this installation).
  - ModelService: `metadata.name`, exactly one model source, a non-empty run
    command, a valid TCP port, and the same runtime/image/namespace rules as
    Pipeline.
- All user-submitted kinds use `manifest.DecodeStrict`: unknown fields,
  multiple YAML documents, and removed placement fields are rejected.
- `pkg/manifest/k8s` is a **separate, unrelated** helper package — just
  label/annotation constants (`LabelManagedBy`, `LabelWorkloadID`,
  `AnnotationRunID`, etc.) used to stamp and later select the real
  Kubernetes objects Piper creates. It is not a schema and has no
  `Validate()` — do not confuse it with the YAML manifest kinds above.

## Deletion Semantics — No General Soft-Delete

Piper does not use `deleted_at` soft-delete as a general pattern, and new
work should not introduce one. The schema has exactly one `deleted_at`
column (`mlflow_integrations`), and it exists for a narrow, local reason:
`mlflow_experiment_links`/`mlflow_run_links` reference the integration row
through a composite FK, and hard-deleting it would CASCADE-wipe their
mapping history — the column is an FK-anchor-preservation trick, not
evidence of a repo-wide "keep everything for undo/audit" philosophy. Do not
reach for it just because a resource "feels like" it should be recoverable.

When a resource's data must survive the deletion of something else it
normally belongs to, the established fix is to **drop the FK and treat the
parent id as a plain tag**, not add a `deleted_at` flag:
`internal/store/migrations/sqlite/00047_history_drop_project_fk.sql` did
exactly this for `notebook_history`/`service_history` — they have no FK to
`projects(id)` at all, and `internal/retention`'s TTL jobs are their only
lifecycle policy, independent of whether the project they reference still
exists.

When a resource has no independent reason to survive at all, prefer
removing the ability to delete it manually over adding a soft-delete escape
hatch. Pipeline Run History's manual "Delete run" button was removed
entirely (not converted to soft-delete) specifically to match
Notebook/Serving history, neither of which ever exposed a manual delete —
their lifecycle is governed solely by automatic retention. Before adding
`deleted_at` to a table, check whether the actual requirement is "another
table's FK needs this row to keep existing" (soft-delete fits) or "this data
should outlive a different parent resource" (drop that FK instead) or
"nothing needs this to be deletable by a user at all" (remove the delete
path, lean on retention).
