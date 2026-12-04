# Storage and Artifacts

> Read this when: touching the artifact store, `storage:` config, `OutputDir`, or anything that reads or cleans local run files.

Storage keys and what each workload may reach are defined in [the architecture overview](../../architecture/overview.md) §2–§3; this page is the code-level rules.

## Configuration and reachability

- Artifact storage is configured in exactly one place, the server config's
  `storage:` block. The removed live-edit path's `<data_dir>/storage.yaml` is
  not read; if one is present, startup fails with a message to move it
  (`refuseLegacyStorageFile`), because ignoring it silently would switch the
  backend under an installation that relied on it.
- Storage reachability differs by runtime: Kubernetes Job pods and Docker
  containers cannot reach the host's local filesystem directly, so when
  Piper's built-in file store is used, `runtime.workload_url`
  (`runtime.docker.workload_url` for Docker) is the private HTTP endpoint base
  given to the workload instead of a raw `file://` path. Baremetal
  subprocesses share the host filesystem directly and need no such rewrite —
  `runtime.baremetal` has no `workload_url` field.

## Workspace vs. Artifact Repository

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
after the config default is applied — a real local QA pass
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
