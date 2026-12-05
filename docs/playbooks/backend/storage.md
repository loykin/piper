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
  (`storage.Open`, `pkg/storage/helpers.go`); any other scheme fails at
  startup. `storage.credentialRef` names a system credential of kind `s3`
  and applies only to `s3://` (`injectStorageCredential`).
- With no `storage.url`, the store is a `LocalStore` at `OutputDir/store`
  (`resolveStorageURL`). Kubernetes Job pods and Docker containers cannot
  reach the host's local filesystem, so when the built-in file store is used
  the workload gets an HTTP base instead of the raw `file://` path:
  `<workload_url>/store`. The workload URL is `runtime.workload_url` (k8s)
  or `runtime.docker.workload_url` in the server YAML, and
  `Config.Runtime.K8s.WorkloadURL` / `Config.Runtime.Docker.WorkloadURL` in
  the library config. Baremetal subprocesses share the host filesystem and
  need no rewrite — `runtime.baremetal` has no `workload_url` field.
- `/store/*key` (GET, list, PUT, DELETE) is registered only when the store is
  a `LocalStore` (`registerStoreRoutes`, `internal/app/serve.go`), behind
  `workloadTokenMiddleware`, which checks `Authorization: Bearer
  <ServerConfig.WorkloadToken>`. The token is installation-wide. When it is
  not configured, the CLI generates it with the other server secrets in
  `server.data_dir/.server-secrets.yaml` (`cmd/piper/config/server_secrets.go`);
  trusted mode leaves it empty, and an empty token skips the check. Don't add
  a second route into the built-in store or a second token for it; why
  workloads call back at all is in [the execution model](../../architecture/execution-model.md).
- The `file://` → `/store` rewrite currently exists in three places
  (`internal/pipelinedispatch/docker.go`, `internal/k8sruntime/pipeline/runtime.go`,
  `pkg/serving/dispatch/localdriver/k8s/driver.go`). Change all three together.

## Workspace vs. Artifact Repository

Two distinct, independently-lifecycled things live under `OutputDir`, and
code that reads or cleans up local files must be deliberate about which one
it means:

- **Workspace** (`OutputDir/<runID>/<step>/`): the ephemeral directory a
  step's own process/container writes to while running. Tied to the run's
  lifecycle — cleaned up by `runTTL` (`runlifecycle.Manager.DeleteRunWithArtifacts`
  / `DeleteRunsWithArtifacts`, which call `deleteRunWorkspace` through
  `Deps.DeleteWorkspace`) or by the orphan sweep (`App.cleanupOrphanArtifacts`),
  which runs whether or not a Store is configured.
- **Artifact repository** (`p.store`, a `storage.Store` — `LocalStore`
  rooted at `OutputDir/store` by default, or S3/HTTP/cloud when configured):
  the durable, keyed (`{runID}/{step}/{artifactName}/…`) copy that
  `uploadOutputs` (`pkg/pipeline/worker/agent/runner.go`) writes after each
  step completes, for every runtime including baremetal. Cleaned up by
  `artifactTTL` (via `deleteArtifactsFromStore`) — independently of
  `runTTL`, so an expired artifact doesn't have to take the run record with
  it, and vice versa. The key layout is today's; the target layout is in
  [the architecture overview](../../architecture/overview.md) §2.1.

`artifact.Resolver` (`internal/artifact/resolver.go`) is the one place that
turns a ModelService source into a store key. `Resolve(ctx, projectID, ref)`
returns `Model{RunID, Key}`:

- `from_upload: <name>` → the upload row of *that project*
  (`UploadRepo.GetByName`) → `objectkey.Upload(project, id)`.
- `from_artifact` → the run of *that project* (`RunRepo.Get(projectID, …)`,
  or the latest succeeded run of the pipeline in that project). A run of
  another project is "not found" (A8). It rejects a run whose recorded
  storage backend differs from the live one, then requires at least one
  object under the artifact key in the store — the workspace copy is never
  read (A5).

Every "does not exist" case wraps `serving.ErrModelNotFound`, which the
serving API maps to 400 (deploy and restart). A nil `Store` is an error.

Drivers say where they need the model (`Driver.ModelTarget()`):

- `ModelTargetRemote` (k8s): the driver gets the key and an init container
  fetches it from the store (`--artifact-key`); the server never downloads.
- `ModelTargetLocal` (baremetal, docker): `Resolver.LocalPath` gives a host
  directory. `Store` is a `*storage.LocalStore`: read directly from
  `store.Root()`. `Store` is remote (S3/HTTP/cloud): stage a copy once under
  `OutputDir/artifact-cache/…` (`artifact.CacheDirName`) and reuse it.

## Uploads

An upload (`pkg/upload`, table `uploads`, routes in `internal/app/uploads.go`)
is a named, write-once file set of one project, stored under
`objectkey.Upload(project, id)` = `projects/<p>/uploads/<id>/`. The id is
random, so a deleted and re-created name never reuses old objects. There is
no update: creating an existing name is 409; to change it, delete and
create again. Delete removes the row first (services that reference the
name then fail with 400 at the next deploy/restart), then the prefix.
Project delete removes `objectkey.Project(p)`. Keys are built only through
`internal/objectkey`.

The orphan sweep (`App.cleanupOrphanArtifacts`, `internal/app/piper.go`)
deletes top-level `OutputDir` entries that are not a known run ID, so every
non-run directory under `OutputDir` must be excluded there. Today it
excludes `artifact.CacheDirName`, `.results` (the baremetal driver's
task/result bookkeeping, see `pkg/pipeline/pipelinedriver/baremetal`),
and — when nested under
`OutputDir` — the `LocalStore` root (computed with `filepath.Rel`; a custom
`storage.url` can point anywhere), `runtime.baremetal.meta_dir`,
`notebook.notebooks_root` and the stats spool directory. A new directory
under `OutputDir` must be added to this list.

**`OutputDir` is resolved to an absolute path once, in `app.New`**, right
after the config default is applied. The code default is `./piper-outputs`
(`DefaultConfig`, and `server.data_dir` in `cmd/piper/config/defaults.go`);
the shipped `config/piper.yaml` sets `./piper-data`. A relative `OutputDir`
breaks `filepath.Rel` against the `LocalStore`'s always-absolute `Root()`
(the sweep exclusion then silently fails) and is not a valid Docker
bind-mount source. Don't add a relative-`OutputDir` code path downstream —
use the already-absolute `cfg.OutputDir`.

## `storage.DownloadDir` — whole path segments

`storage.DownloadDir(ctx, store, prefix, dir)` treats `prefix` as a whole
path segment: it downloads the object whose key is exactly `prefix`, or the
objects under `prefix/` — never keys that merely start with the same string
(artifact `model` does not pull `model-v2/…`). Callers may pass the prefix
with or without a trailing slash.

## `storage.Store.List` — Delimiter-Scoped Listing

`List(ctx, prefix, delimiter string) ([]ObjectInfo, error)` supports two
distinct modes, and callers must pick the right one deliberately:

- **`delimiter == ""`** — fully recursive. Use this for anything that needs every key under a prefix in one
  call: artifact download/cleanup (`internal/app/artifacts.go`), viewer file resolution
  (`pkg/viewer/manager.go`), template snapshot rollback
  (`pkg/template/handler.go`).
- **`delimiter != ""`** (in practice always `"/"`) — one level only, S3
  `ListObjectsV2` `Delimiter` semantics (the same convention the AWS/MinIO
  consoles use to render a folder tree from a flat key namespace).
  Keys deeper than one segment past `prefix` collapse into a single
  `ObjectInfo{IsDir: true}` per immediate subfolder; drill in by calling
  `List` again with that entry's `Key` as the new `prefix`. No server code
  uses this mode today (the uploads list reads the recursive mode); keep it
  correct in every backend.

All 4 backends (`S3Store`, `LocalStore`, `HTTPStore`, `MemStore`)
implement both modes natively: S3 uses its delimiter primitive; `LocalStore` walks an
`os.Root` with `fs.WalkDir` for recursive listing and reads one directory
(`root.Open` + `ReadDir`) when a delimiter is set. `HTTPStore`'s wire
protocol (`GET {baseURL}/?prefix=&list=1&delimiter=`) returns the full
`[]ObjectInfo` (including `IsDir`) as JSON.

Adding a new `Store` implementation must implement both modes — don't ship
one that only does recursive listing and silently ignores `delimiter`.
