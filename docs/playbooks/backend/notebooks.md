# Notebooks

> Read this when: changing notebook servers, volumes, history, the notebook proxy, or MCP executions.

## Drivers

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

## Lifecycle and history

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

## Access

- The browser proxy group (`internal/app/serve.go` `proxyAPI`) only guarantees
  ProjectRoleViewer. The notebook proxy requires ProjectRoleMember on its own
  route — JupyterLab kernels and terminals execute code — so check the role a
  proxied workload actually needs when adding one there.
- Notebook executions (`pkg/notebook/execution`, "MCP Executions" in the UI)
  exist for AI clients: they are created only by the MCP tools
  `piper_execute_notebook` / `piper_execute_cell`, which check the member
  role themselves because the MCP endpoint admits viewers for its read
  tools. REST has no create route — it lists, approves, denies and cancels.
