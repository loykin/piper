# Storage and Artifacts

> Read this when: touching the artifact store, `storage:` config, `OutputDir`, or anything that reads or cleans local run files.
> Parent: [components.md#storage](../../architecture/components.md#storage)

Storage keys and what each workload may reach are defined in [the architecture overview](../../architecture/overview.md) §2–§3; this page is the code-level rules.

## Configuration and reachability

- Artifact storage is configured in exactly one place, the server config's
  `storage:` block ([ADR 0005](../../decisions/0005-storage-configured-in-one-place.md)).
  Nothing else configures it, and nothing looks for an old override file
  ([ADR 0009](../../decisions/0009-remove-the-legacy-storage-yaml-refusal.md)).
- Supported `storage.url` schemes are `s3://`, `file://` and `http(s)://`
  (`storage.Open`, `internal/storage/helpers.go`); any other scheme fails at
  startup. `storage.credentialRef` names a system credential of kind `s3`
  and applies only to `s3://` (`injectStorageCredential`).
- The store is required. With no `storage.url`, it is a `LocalStore` at
  `OutputDir/store` (`resolveStorageURL`). `app.New` fails when
  `storage.Open` fails; there is no store-less mode and no
  `storage.disabled` key. Every artifact read and write goes through the
  store, and the agent refuses to start without store access (`task.Access`).
- Changing `storage.url` moves nothing: until the objects are copied, reads of
  artifacts, snapshots and uploads written under the old store answer 404
  (a plain not found). Nothing records which store a row was written under,
  and there is no mismatch diagnostic. A copy is enough because a `LocalStore`
  path is the key and no row holds a store address; keep both true
  ([the user's steps](../../../deploy/k8s/README.md#move-from-the-built-in-store-to-s3)).
- The running store tells about itself (`Store.Describe`), and `GET /system/settings`
  (`internal/execplane/describe.go`) shows it with a bounded (5 s) one-level `List` of
  `objectkey.Projects()` as its health. There is no route that writes the
  storage config or dials a candidate one; `piper config validate` checks a
  config offline.
- Ask the store, not its type: `HostFolder(key)` answers whether a folder is on
  this host. Outside `internal/storage` only the place that puts a credential into
  `storage.url` names a scheme (`injectStorageCredential`).
- How a workload reaches the store is planned in one place,
  `internal/access` (the `planAccess` owner;
  [design §6](../../design/project-isolation.md#6-access-path-step-5)), as
  one strategy per concern that `composeAccess`
  (`internal/execplane/runtime_composition.go`) picks for the runtime:
  steps `DirectSteps` (baremetal) or `StoreSteps` (docker, k8s); folders
  `HostFolders` (baremetal, docker) or `FetchFolders` (k8s); `/store` mounted
  for docker and k8s. Dispatch backends call the composed step planner
  (`PlanStep(ctx, task.ProjectID)`) right before
  `Driver.Start` (recovery re-dispatch goes through the same path) and put
  `plan.Access` into `task.Access` and the roots into
  `ExecSpec.InputDir`/`OutputDir`:

  | | baremetal | docker / k8s |
  |---|---|---|
  | `Access` | the server's own store URL (incl. an injected s3 credential) and `storage.token` | `runtime.workload_url` + `/store`, project token |
  | `InputDir` / `OutputDir` | `OutputDir/work` (`objectkey.WorkRoot`) | `/piper-inputs`, `/piper-outputs` |

  Serving calls the composed folder planner (`Folder(ctx, p, key)`) for the model
  folder (`folderserver.Folder`, see [Model folders](#model-folders-for-serving)).
  Nothing else builds a store URL for a workload, rewrites `file://`, or
  names the `/store` route: a lint (`scripts/check-store-route.sh`,
  `make lint`) fails on a `"/store` literal outside `internal/access`.
- **Delivery.** `task.Access` travels only in the task file (0600 under
  `OutputDir/work/.results` on baremetal, copied into the container on
  docker, the per-task Secret volume on k8s). It is never on argv or in
  env: `agent.BuildAgentExec` takes no store fields, and the agent reads
  `task.Access` from its task file. A k8s service's fetch access travels
  only in its access Secret's `access.json`, a file on the
  `artifact-download` init container.
- **Project token.** `"ppt1." + p + "." + base64url(HMAC-SHA256(server.workload_key, "piper/project-token/v1\x00" + p + "\x00" + created_at))`
  (unpadded base64url), where `created_at` is this installation's
  `projects.created_at` in RFC 3339 UTC with nanoseconds, read from the row
  both when the token is issued (`Tokens.Token`) and when it is verified
  (`Tokens.Authorize`, constant-time compare). A deleted and re-created
  project gets a new `created_at`, so old tokens answer 401. Both drivers
  read `created_at` back identically (`repotest.ProjectCreatedAtSuite`;
  PostgreSQL keeps microseconds). The token is never stored.
- **`server.workload_key`** is the HMAC key. It is generated into
  `server.data_dir/.server-secrets.yaml` when not configured, in every mode
  (trusted and member mode too), and never leaves the server. Rotating it
  invalidates every project token. `app.Config.Validate` requires it, and
  `runtime.workload_url` (`Config.Runtime.WorkloadURL`, one key), for docker
  and k8s whatever the backend. `runtime.workload_url` must reach the
  workload listener, never `server.http_addr`.
- **Workload listener.** Every execution plane serves `/store` (docker and
  k8s), `/metrics` and `/health` on its own listener at
  `runtime.workload_addr` (`Config.Runtime.WorkloadAddr`, default `:8081`)
  with `server.tls`: `execplane.App.WorkloadHandler` (`internal/execplane/serve.go`), served
  by `App.ServeWorkload`. The Home process starts it beside the control
  listener (`App.Serve`); a Member serves only it and rejects
  `server.http_addr`. In home mode the two addresses must differ
  (validated). The control listener (`server.http_addr`, `App.Handler`)
  serves no `/store`, and the workload listener serves no `/api`, UI or
  project proxy, so the address a workload is given carries no `/api`, in
  trusted mode too. Embedders that run their own `http.Server` mount
  `Piper.WorkloadHandler` where `runtime.workload_url` points.
- **Trusted mode and the control listener.** The workload listener keeps a
  workload inside its own project, but the control listener in trusted
  mode (`server.allow_insecure_trusted_mode`) treats every caller as a
  system admin, and that includes a workload that can open a connection to
  it. The project-isolation guarantee
  ([ADR 0007](../../decisions/0007-projects-isolate-workload-data.md))
  therefore holds only with auth on the control plane, or with a network
  policy that keeps workloads off the control port (`server.http_addr`).
- **`/store`** (`Tokens.RegisterStore`) is mounted on the workload
  listener for docker and k8s, for every backend (local, s3, http), and
  not for baremetal. Each installation serves its own store to its own
  workloads, with tokens from its own key and `projects` rows:
  - `PUT /store/*key` (body streamed into `Store.Put`; `S3Store.Put` spools
    an unseekable body to a temporary file, which the SDK needs on a
    plain-HTTP endpoint), `GET /store/*key` (streamed), and
    `GET /store/?list=1&prefix=…[&delimiter=…]` (JSON `[]storage.ObjectInfo`,
    the `HTTPStore` wire format).
  - `Authorization: Bearer <project token>` is required: none or an invalid
    one → 401. The key or list prefix must be under
    `objectkey.Project(p)` of the token's project (`objectkey.ProjectOf`,
    which rejects `..` and empty segments) → else 403.
  - There is no `DELETE`: no workload deletes objects.
  - It keeps the blob body limit (`isBlobRoute` → `access.IsStoreRoute`).
  - Don't add a second route into the store or a second token for it; why
    workloads call back at all is in
    [the execution model](../../architecture/execution-model.md).
- **`/metrics`** is served on both listeners and accepts only
  `Authorization: Bearer <server.metrics_token>` (generated like the
  workload key); never a session, a storage token or a project token. The
  workload listener's `/metrics` adds the run/queue collector
  (`piperCollector`); the control listener's has the process registry only.
- **`driver.k8s.pod_template`** may not reference a Secret named `piper-*`
  (`volumes[].secret`, `projected.sources[].secret`,
  `env[].valueFrom.secretKeyRef`, `envFrom[].secretRef`, in every container
  and init container) or mount a `hostPath` volume
  (`manifest.DriverK8sSpec.Validate`, called by `Pipeline.Validate` and
  `Notebook.Validate`). Every Secret Piper creates starts with `piper-`. A
  workload's ServiceAccount stays with cluster RBAC, outside the guarantee
  ([ADR 0007](../../decisions/0007-projects-isolate-workload-data.md)).
- **Baremetal** steps run as the server's OS user and get the server's own
  store with no project token; projects are not isolated. `app.New` logs
  that once at startup.

## Keys and local paths: `internal/objectkey`

`internal/objectkey` is the only code that builds a storage key or a local
path derived from one ([design §1](../../design/project-isolation.md#1-names-one-owner-internalobjectkey)).
Every key is under its project:

| Object | Key | Built by |
|---|---|---|
| Run artifact | `projects/<p>/runs/<pipeline>/<run>/<step>/<artifact>/…` | `objectkey.Artifact` |
| A step attempt's log, beside the step's folder | `projects/<p>/runs/<pipeline>/<run>/<step>.<attempt>.log` | `objectkey.StepLog` |
| A run's objects (TTL, run delete) | `projects/<p>/runs/<pipeline>/<run>/` | `objectkey.Run` |
| Template snapshot | `projects/<p>/snapshots/<template>/<version id>/…` | `objectkey.Snapshot` |
| Upload | `projects/<p>/uploads/<name>/…` | `objectkey.Upload` |
| Everything a project owns | `projects/<p>/` | `objectkey.Project` |

- A run's and a template version's id is
  `<name>-<yyyymmdd>-<hhmmss>-<8 hex>[-<part>]`, in UTC. `internal/nameid` is the one
  owner of that rule: it makes the id and reads the name out of it. The folder comes
  from the id, in `objectkey` alone, so nothing passes the name along.
- What a file is for is said by its path alone. Never add a table that repeats
  what the store holds.
- Constructors panic on an empty segment or one with `/`, `\`, `.` or
  `..`: their inputs are server-generated ids and names `Pipeline.Validate`
  already checked. Code that takes a run id, step or artifact name from a
  request checks it with `objectkey.CheckSegment` first and answers 404 or
  400. An upload's file path is user input and goes through
  `objectkey.CleanUploadPath`. `objectkey.ProjectOf(key)` returns the
  owning project of a raw key and rejects `..`, a leading `/` and empty
  segments.
- Local roots under `OutputDir` use the same keys, through
  `objectkey.LocalPath(root, key)`:
  - `OutputDir/work/` (`objectkey.WorkRoot`): step workspaces,
    `work/projects/<p>/runs/<pipeline>/<run>/<step>` (`objectkey.StepWorkspace`). On
    baremetal the agent's output root is `OutputDir/work` itself; on docker
    and k8s the same layout is under `/piper-outputs` inside the container.
    `InputDir` uses the same layout.
  - `OutputDir/cache/` (`objectkey.CacheRoot`): staged copies of
    remote-store objects at their key, made by `HostFolders.Folder`.
  - `OutputDir/prepared/` (`objectkey.PreparedRoot`): what steps with
    `run.reuse_prepare` made, `prepared/projects/<p>/<key>` (`internal/prepared`).
    Its `<key>.lock` stays when the directory is deleted.
- A key is only a string, and which project it belongs to is decided from that
  string (`objectkey.ProjectOf`). A store takes it as it is: it never trims,
  resolves or replaces anything in it, or it would open another file than the
  one that was checked. The local store refuses a key with an empty, `.` or `..`
  part. Clean a path a user wrote where the key is made
  (`CleanUploadPath`, `notebook.CleanWorkspacePath`).
  `FuzzLocalStoreIsAnObjectStore` compares the local store with one of plain strings.
- A lint (`scripts/check-objectkey.sh`, run by `make lint` in CI) fails on
  a string literal starting with `projects/` or `snapshots/`, the literal
  `"/runs/"`, or `filepath.Join(…OutputDir…, …RunID…)` outside
  `internal/objectkey`.
- `storage.DeletePrefix(ctx, store, prefix)` deletes every object under a
  key prefix (recursive `List`, then `Delete` in batches of 1000). Use it
  for every prefix delete; don't write another list-and-delete loop.

## Workspace vs. Artifact Repository

Two distinct, independently-lifecycled things live under `OutputDir`, and
code that reads or cleans up local files must be deliberate about which one
it means:

- **Workspace** (`OutputDir/work/projects/<p>/runs/<pipeline>/<run>/<step>/`): the
  ephemeral directory a step's own process/container writes to while
  running. Every attempt starts with it empty: `Runner.Run`
  (`internal/pipeline/worker/agent/runner.go`) clears it and the input
  staging first. It goes with the run's files
  (`projectfiles.Files.DeleteRun`): by `run_ttl`, `artifact_ttl` and `max_runs`.
- **Artifact repository** (`p.store`, a `storage.Store` — `LocalStore`
  rooted at `OutputDir/store` by default, or S3/HTTP/cloud when configured):
  the durable copy under `objectkey.Artifact(p, run, step, artifact)`. The
  server clears the step's prefix (`objectkey.Step`) right before each attempt
  starts (`access.PrepareStep`), so two attempts never mix. It holds what
  `uploadOutputs` (`internal/pipeline/worker/agent/runner.go`) writes after each
  step completes, for every runtime including baremetal. `artifact_ttl` deletes it, and
  the copy a service may have staged under `CacheRoot`, and leaves the run with its
  metrics; `run_ttl` and `max_runs` delete it with the run. Artifact list and download
  (`piperArtifacts`) read only the store, under
  the request's project.

`artifact.Resolver` (`internal/artifact/resolver.go`) is the one place that
turns what a manifest names into a store key. It returns `Folder{RunID, Key}`:

- `Upload` (`from_upload: <name>`) → the upload of *that project* →
  `objectkey.Upload(project, name)`.
- `Artifact` (`from_artifact`, an `artifact.Ref`) → the run of *that project* (`RunRepo.Get(projectID, …)`,
  or the latest succeeded run of the pipeline in that project). A run of
  another project is "not found" (A8). It requires at least one object
  under `objectkey.Artifact(project, run, step, artifact)` in the store —
  the workspace copy is never read (A5).

Every "does not exist" case matches `artifact.ErrNotFound`, which the
serving API maps to 400 (deploy and restart).

### Model folders for serving

The resolver answers only "which folder". How the workload gets it is
the composed folder planner (`access.HostFolders` or `access.FetchFolders`,
`Folder(ctx, projectID, key)`), which returns a `folderserver.Folder` per runtime (the type is part of the
driver contract):

- baremetal and docker: `HostDir`. With a `*storage.LocalStore` it is the
  folder itself, `objectkey.LocalPath(store.Root(), key)`. With a remote
  store (s3/http) it is a copy at `objectkey.LocalPath(CacheRoot, key)`,
  fetched at every start, because Files can replace a file under any key.
  The files are downloaded into a temporary sibling and moved in one by
  one: a failed download leaves the copy alone, and the folder a running
  container has mounted stays.
  Baremetal gives the program `HostDir` (as `$PIPER_MODEL_DIR`, or `$PIPER_LOG_DIR`
  for a TensorBoard); docker bind-mounts it read-only at `/piper/model` or `/piper/logs`.
- k8s: `Fetch{Access: {runtime.workload_url + "/store", project token}, Key}`.
  The init container downloads the key through `/store`, for every backend;
  the server never downloads and the store's own credentials never reach
  the cluster.

## Uploads

An upload (`internal/upload`, routes in `internal/execplane/uploads.go`) is the folder
`objectkey.Upload(project, name)` = `projects/<p>/uploads/<name>/` and has no row: it
exists while a file is in it, so one put or deleted in Files is listed or gone on the
Models page too. Creating an existing name is 409. Delete answers 409 while a
service's YAML names the upload (on baremetal and docker it reads those very files).

There is no orphan sweep: everything a project owns is under its
`projects/<p>/` key (store, work root, cache root), project admins can delete
what nothing uses ([deletion](deletion.md#stored-files)), and project delete
removes those prefixes ([deletion](deletion.md#project-delete)).

**`OutputDir` is resolved to an absolute path once, in `app.New`**, right
after the config default is applied. The code default is `./piper-outputs`
(`DefaultConfig`, and `server.data_dir` in `cmd/piper/config/defaults.go`);
the shipped `config/piper.yaml` sets `./piper-data`. A relative `OutputDir`
breaks `filepath.Rel` against the `LocalStore`'s always-absolute `Root()`
(the sweep exclusion then silently fails) and is not a valid Docker
bind-mount source. Don't add a relative-`OutputDir` code path downstream —
use the already-absolute `cfg.OutputDir`.

## `ListPath`, `DownloadDir`, `DeletePath` — whole path segments

`storage.DownloadDir(ctx, store, prefix, dir)` treats `prefix` as a whole
path segment: it downloads the object whose key is exactly `prefix`, or the
objects under `prefix/` — never keys that merely start with the same string
(artifact `model` does not pull `model-v2/…`). Callers may pass the prefix
with or without a trailing slash. `storage.ListPath` is that rule, and
`storage.DeletePath` deletes by it and says whether anything was there.

## `storage.Store.List` — Delimiter-Scoped Listing

`List(ctx, prefix, delimiter string) ([]ObjectInfo, error)` supports two
distinct modes, and callers must pick the right one deliberately:

- **`delimiter == ""`** — fully recursive. Use this for anything that needs every key under a prefix in one
  call: artifact listing (`internal/execplane/artifacts.go`), `storage.DeletePrefix`.
- **`delimiter != ""`** (in practice always `"/"`) — one level only, S3
  `ListObjectsV2` `Delimiter` semantics (the same convention the AWS/MinIO
  consoles use to render a folder tree from a flat key namespace).
  Keys deeper than one segment past `prefix` collapse into a single
  `ObjectInfo{IsDir: true}` per immediate subfolder; drill in by calling
  `List` again with that entry's `Key` as the new `prefix`.
  `prefix` is a string, not a folder: `runs/iris-` lists what in `runs/`
  begins with `iris-`, and costs no more than that. The
  project's file browser uses it (`internal/execplane/files.go`).

All 4 backends (`S3Store`, `LocalStore`, `HTTPStore`, `MemStore`)
implement both modes natively: S3 uses its delimiter primitive; `LocalStore` walks an
`os.Root` with `fs.WalkDir` for recursive listing and reads one directory
(`root.Open` + `ReadDir`) when a delimiter is set. `HTTPStore`'s wire
protocol (`GET {baseURL}/?prefix=&list=1&delimiter=`) returns the full
`[]ObjectInfo` (including `IsDir`) as JSON.

Adding a new `Store` implementation must implement both modes — don't ship
one that only does recursive listing and silently ignores `delimiter`. Its
`Describe` says what kind it is and what an administrator should know, without a
secret (`settings.Address` for a URL).
