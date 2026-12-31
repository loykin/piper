# Notebooks

> Read this when: changing notebook servers, volumes, history, the notebook proxy, or MCP executions.
> Parent: [components.md#notebooks](../../architecture/components.md#notebooks)

## Drivers

- Notebook has the same `docker`/`baremetal` direct-runtime treatment as
  pipeline: `internal/notebook/dispatch/localdriver.Driver` implements
  `notebook.Driver` with `internal/hostserver` for the life of a server
  ([runtime-drivers](runtime-drivers.md#lifecycle-and-reporting)) and
  `internal/notebook/notebookdriver`'s docker/process backends for what it runs;
  `internal/execplane/runtime_composition.go` (`composeNotebookRuntime`) picks
  both (`localdriver.Config`). `notebook.Manager` never trusts `Driver.Start`'s
  returned status — status changes are persisted only when reported later
  through the driver's `ReportStatus` callback, which is wired to
  `notebook.StatusSink.Update` and carries a `notebook.StatusReport`. So
  `localdriver.Driver.Start` returns fast with what the server will have (token,
  endpoint, work dir, env), and the outcome is reported later.
- The sink writes a stopped/failed report through `FinishRun` and any other
  report through `Repository.ApplyStatusReport`, which sets the status and its
  reason. It never reads the row and writes it back, so what
  `Manager` wrote meanwhile (`SetRuntime`) stays. Volume rows
  are written one column per method (`VolumeRepository.SetStatus`,
  `SetWorkDir`); only `SetStatus` changes `status`, so a volume released
  while a start is in flight stays released.
- Notebook runtimes differ only in providing the environment. Every driver
  launches Jupyter with a per-start token that Piper's proxy injects
  (baremetal included — its port is reachable from the host). A status write
  always carries its reason (`Repository.SetStatus(…, status, reason)`,
  `StatusReport.Reason`): the driver's failure message is stored on the
  record and replaced by the next status, and the UI only displays it. The
  container image is read from the stored manifest (`notebook.ManifestImage`),
  never stored separately. `Driver.ValidateSpec` is the runtime's only
  gate: placement.runtime, and what the runtime needs from its block
  (docker: an image; k8s: an image in `driver.k8s` or on the pod_template's
  notebook container, a namespace in `runtime.namespaces`; baremetal:
  nothing). `Driver.ValidateNewVolume` (k8s: `volume.size`) runs only on
  `Create`, which provisions a volume. Both run before Manager creates any
  record, so the API answers 400 instead of leaving a failed notebook; the settings API exposes the namespace list so forms
  default to the server's value.
- On baremetal the process provisr starts does everything: it creates and fills
  the venv if needed, runs `prepare` and becomes Jupyter (`venvSetup`,
  `launchCommand`). Never run a part of it in Piper: it would end with Piper, and
  nobody would report its end
  ([execution model](../../architecture/execution-model.md)). Each line of the
  setup looks at what is there, so an interrupted one is completed by the next
  start. The output is in the notebook's log.
- On docker and baremetal a notebook is `running` when Jupyter answers, also one
  found after a restart. There is no time limit, because an install has none. The reason of a
  failed start is the last line of its log. On K8s the kubelet looks: the
  notebook container has a readiness probe on Jupyter's port, unless the
  pod_template brings one, and the pod is ready when it is open. Not a startup
  probe, which would kill a long `prepare`.
- `prepare.steps[]` run on every runtime, in order, by the script that services use too
  (`process.LaunchArgs`); a step names no
  backend (`prepare.steps[].backend` was removed; a stored manifest that
  still has it fails to parse, [ADR 0008](../../decisions/0008-no-pre-release-compatibility.md)).
- Docker and baremetal notebooks get a host port from `notebook.port_range`
  ([runtime-drivers](runtime-drivers.md#lifecycle-and-reporting)). The CLI rejects a
  range that contains the `server.http_addr` or `runtime.workload_addr` port
  (`validateNotebookPortRange`).
- Notebook additionally has a K8s direct-runtime path:
  `internal/notebook/dispatch/localdriver/k8s.Driver` implements `notebook.Driver`
  directly against `kubernetes.Interface` (StatefulSet + PVC +
  Service), selected by the same `cfg.Runtime.Type` switch. It is a separate
  package from the docker/process `localdriver` because K8s notebooks need a
  different lifecycle (StatefulSet + PVC + polling-based readiness) than
  `hostserver` has. `Start` returns
  fast with connection info and no status (`starting` is written by
  `Manager`, `StartRun` or `Create`); the real `running`/`failed` transition is
  detected by a long-running `Observe` goroutine (started once in `app.New`,
  independent of any connection lifecycle) that polls StatefulSet readiness
  and reports through the same `ReportStatus` callback.
  When it is `failed` is decided as for services
  ([serving](serving.md#drivers), `k8smanifest.PodFailureReason`).
  `Endpoint` is a plain `http://<Service address>:8888` URL. It is not the
  Service's name: each start creates the Service anew, and the name still
  resolves to the deleted one for some seconds. This
  requires Piper to have cluster-internal network reachability to the target
  namespaces (e.g. deployed as a pod in the same cluster with
  `runtime.in_cluster: true`). `internal/notebook/handler.go`'s `proxyNotebook`
  reverse-proxies directly to `Endpoint` (mirroring `internal/serving/proxy.go`).
- `Manager` records what `Driver.Start` returned with `Repository.SetRuntime`
  (`recordStart` in `internal/notebook/manager.go`), the same pattern as serving:
  it writes runtime fields only (work dir, endpoint, token, env),
  never status, so a status the driver already reported survives. An end does
  not clear them either: Kubernetes may restart a failed container, and the
  notebook then runs at the same address with the same token. Whether a
  notebook can be reached is its status, which the proxy checks. `SetRuntime` returns `ErrNotFound` when the row is
  gone (deleted during Start). Don't add a full-row `Update` after `Start`.
- `Manager.CreateWithVolume` marks the volume bound before `Driver.Start`;
  neither it nor `Manager.Restart` writes to the volume afterwards.

  Template snapshot capture (pipeline-template creation's local-source
  upload, `internal/template/handler.go`'s `uploadSnapshot`) reads a notebook
  volume's live files through `notebook.WorkspaceReader`
  (`internal/notebook/workspace.go`), wired per `runtime.type` in
  `internal/execplane/runtime_composition.go` (required; the handler has no
  fallback): `LocalWorkspaceReader` for
  baremetal/docker, which opens the volume directory with `os.OpenRoot` and
  reads through `root.Stat`/`root.Open`, and
  `internal/notebook/dispatch/localdriver/k8s.WorkspaceReader` for K8s, which
  execs (`remotecommand`, the kubectl-exec equivalent) into the pod that
  mounts the volume. While a notebook uses the volume that is the notebook's
  pod: a volume is ReadWriteOnce, so a second pod would have to fit on the
  same node. When none does, the reader starts a Job,
  `piper-nb-reader-<volume>`, whose pod mounts the volume read-only, and waits
  for it; a stopped notebook's volume can be browsed and made into a template
  like a running one's. Kubernetes removes the Job after 15 minutes, a read
  within that time uses the same pod, and nothing about it is stored.
  `Driver.Start` and `DeprovisionVolume` delete it first, as it would hold the
  volume. Kubernetes puts the pod where the volume is; the reader tolerates
  `NoSchedule` taints, since that may be a GPU node. It uses the namespace's
  default image pull secrets. A notebook that is still starting is an error,
  not a reason for a reader. The `piper-job-launcher` Role bound to the `piper` ServiceAccount
  therefore needs `pods/exec` (`create`) and Jobs — see `deploy/k8s/rbac.yaml`.

  The **separate** `GET /notebook-volumes/:id/files` volume file browser
  endpoint (`internal/notebook/handler.go`'s `listVolumeFiles`, used by the
  frontend's local-source file picker) uses the same `WorkspaceReader`, so a
  K8s volume is listed through a pod rather than treating its container path
  as a host path. Workspace-relative paths are validated
  before either local filesystem access or pod exec, and local reads reject
  symlink escapes outside the volume.
  `GET /notebook-volumes/:id/notebook-cells?path=&tag=` reads through the same
  reader and answers only the source of the code cells with that tag: no
  outputs and no other file's content. What the code means is the editor's
  (`features/pipelines/notebookParams.ts`); the server knows no Python.

## Lifecycle and history

- `Driver.Stop` deletes everything the runtime has for the notebook (on K8s
  the Service, the env Secret and the StatefulSet with its pod) and reports
  `stopped` before it returns; only the volume stays. `Manager.Restart` and
  `Manager.Delete` call it first whatever the status is: a `failed` notebook
  still has a workload on K8s. `Driver.Start` therefore only creates. On K8s a
  new pod waits until the old one is gone, because both have the same name.
- Notebook history (`notebook_history`, the History tab of Notebooks in the
  UI) holds one row per finished run, with the end-status rule both
  histories follow (`internal/history`: `stopped` or `failed`, never a live
  status). `Repository.FinishRun` writes it in the same
  transaction that moves the notebook from a live status to `stopped` or
  `failed`, guarded by the current status, so an end reported twice (Delete's
  stop racing the driver's own report) is recorded once. Every path that ends
  a run goes through it: driver reports via `StatusSink`, start failures in
  `Manager`, and Delete of a live notebook. `StartRun` (restart) records nothing and stamps
  `started_at`, which becomes the row's `deployed_at` column (`started_at` on
  the wire); `Repository.Delete`
  records nothing. A run has one row: when the runtime revives it on its own
  (K8s restarting a crashed container, `failed` → `running` → `failed`, no
  `StartRun`), the next `FinishRun` updates the row with the same
  `deployed_at` to the latest end instead of inserting another.
  Serving history archives on redeploy and delete only (see
  [serving](serving.md#history)). Both history lists take the same query
  (`history.FilterFromRequest`: `name`, `limit`, `offset`), and the name
  filter is applied in the repository query so paging and count agree.
- `Manager.Stop` only calls `Driver.Stop`. If the driver fails, nothing is
  written (`TestManager_Stop_DriverFailureLeavesStatusUnchanged`). Stop of a
  `failed` notebook cleans up the runtime and keeps `failed` and its reason,
  the same rule as serving
  (`TestManager_Stop_FailedNotebookKeepsFailedAndReason`).

## Access

- The browser proxy group (the `/projects/{p}/…` group in `internal/execplane/member_project.go`) only guarantees
  ProjectRoleViewer. The notebook proxy requires ProjectRoleMember on its own
  route — JupyterLab kernels and terminals execute code — so check the role a
  proxied workload actually needs when adding one there.
- The server's log (`GET /notebooks/{name}/logs`, `…/logs/stream`) needs the
  member role too: it shows what the server's users ran. Jupyter prints its
  start arguments, so both drivers hide its token in the lines `Driver.Logs`
  reads, beside the values of `options.env` (`TestNotebookLogHidesTokenAndEnv`).
  The token comes from the row, on K8s from the StatefulSet's arguments
  (`notebook.TokensInArgs`). Nothing is stored; on baremetal the log stays until
  the notebook is started again or deleted, elsewhere it goes with the container.
- Jupyter never receives the user's Piper credentials; the proxy (HTTP and
  kernel websockets) follows
  [api-conventions#proxies-to-workloads-and-members](api-conventions.md#proxies-to-workloads-and-members).
  It still gets its own cookies (`_xsrf`, `username-*`) and the `token`
  query parameter the notebook policy injects.
- Notebook executions (`internal/notebook/execution`, the Agent Access page in
  the UI) are created only through MCP
  ([ADR 0004](../../decisions/0004-notebook-execution-is-mcp-only.md)). The
  MCP tools `piper_execute_notebook` / `piper_execute_cell` check the member
  role themselves, because the MCP endpoint admits viewers for its read
  tools.
- The cells of an execution (`…/notebook-executions/{id}/cells`) are read from
  one document through `loadCode`, which `runExecution` uses too, so the code
  is always checked against `source_sha256`: the document that will run, and
  once the execution ended its result notebook. Outputs are returned only then;
  nothing checks them, since the notebook's user can write the file.
  `runExecution` clears the outputs of the cells it is about to run, so a
  cell it does not reach carries no earlier run's (`TestCellsOfAnEndedExecution`).
- A cell execution stages and writes one cell, never a copy of the notebook
  (`stageCellExecution`, `writeBack`): the cell goes into the notebook as it is
  when the cell has run. `conflicted` means that what would be overwritten
  changed: the replaced cell since the request, or the whole notebook during
  its run ([§6.2](../../design/jupyter-mcp-execution.md),
  `TestCellExecutionWritesOnlyItsCell`).
- The UI never renders HTML or scripts from a cell's output: an agent wrote
  it and the page has the reader's session. It shows text and PNG/JPEG only.
- The MCP endpoint is mounted on every execution plane's project router
  (`member_project.go`); there is no switch to turn it off. Don't add one:
  who may connect is the agent token or session the Home authenticates
  ([ADR 0011](../../decisions/0011-agent-tokens-authenticate-only-mcp.md)),
  and what an agent may run is the project's execution policy
  (`notebook_execution_policy`, default `notebook_execution.mcp_policy`); the
  [runs agents ask for](pipelines.md#runs-over-mcp) follow it too.
- The `initialize` instructions are fixed text (`instructions` in `mcp/handler.go`).
  Never put a description or a name that somebody wrote in them: clients follow them.
  A new tool that changes the order of work, or lifts a limit, changes them too.
- The Member never authenticates an agent token or checks Origin/Host; the
  Home does both before relaying. The Member serves it only at
  `/api/projects/{p}/mcp` (POST JSON-RPC, GET 405, DELETE ends the caller's
  session); an MCP session is opened only by a successful `initialize` and
  is bound to the project, the caller's identity and the negotiated
  protocol version.
