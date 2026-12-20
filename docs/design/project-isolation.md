# Project Isolation

> Status: Accepted — implementation in progress

Change request for [overview §8](../architecture/overview.md#8-order) steps
3, 4, 5 and 7: raw locations (R2); owned names (A1, A7, R3, R4, remote
project lifecycle); the access path (A4, A2, D3, Member workload listener);
hand-offs (A3, A5, A6). Decisions: [ADR 0007](../decisions/0007-projects-isolate-workload-data.md),
[ADR 0008](../decisions/0008-no-pre-release-compatibility.md),
[ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md).
Line numbers below are at commit `319b9d6`.

## Problem

The gaps are listed with evidence in
[overview §4](../architecture/overview.md#41-add-a--missing-structure-each-is-a-confirmed-defect)
and [federation gaps](federation.md#gaps-against-the-target) (G1–G4, G12).
Code reading for this design found four more, added to the overview as
A8–A11:

- `localResolver.Resolve` builds `runID/step/artifact` from an explicit
  `from_artifact.run` without checking that the run is in the caller's
  project (`internal/artifact/localresolver.go:66-79`). Serving any other
  project's model by run id is A1 on the serving path (A8).
- `viewer.Manager.Open` materializes `runID/step/artifact` with no run→project
  check (`internal/viewer/manager.go:91`, `:204`) (A9).
- `viewers` has no FK to `projects` (`00022_viewers.sql`) and
  `projectcleanup` never stops viewers, so a project delete leaves viewer
  rows and processes behind (A10).
- The serving model directory is `OutputDir/models/<service>`
  (`internal/app/piper.go:1119`), without the project: two projects with a
  service of the same name share it (A11).

## Non-goals

[Overview §6](../architecture/overview.md#6-non-goals) applies. Also:
moving a project's data between Members (sharing is the explicit copy of
ADR 0007, not built); network policy or per-project namespaces; isolation on
baremetal; enrollment hardening (step 7).

## Design

### 1. Names: one owner, `internal/objectkey`

New package `internal/objectkey`. It is the only code that builds a storage
key or a local path derived from one. Inputs are already-validated
identifiers: project, run and snapshot ids are server-generated, and step
and artifact names are validated as path components by `Pipeline.Validate`.
Each constructor panics on an empty segment or one containing `/` or `..`,
because that is a programming error.

```go
package objectkey

func Project(p string) string                            // "projects/<p>/"
func Run(p, run string) string                           // "projects/<p>/runs/<run>/"
func Artifact(p, run, step, artifact string) string      // "projects/<p>/runs/<run>/<step>/<artifact>"
func Snapshot(p, snapshotID string) string               // "projects/<p>/snapshots/<id>/"
func Upload(p, uploadID string) string                   // "projects/<p>/uploads/<id>/"; the id is server-generated
func CleanUploadPath(rel string) (string, error)         // a file's path inside an upload; user input, so it returns an error
func ProjectOf(key string) (p string, ok bool)           // for /store scoping; rejects "..", leading "/", empty segments
func LocalPath(root, key string) string                  // filepath.Join(root, filepath.FromSlash(key))
```

Key kinds:

| Kind | Key | Local path (`LocalPath(root, key)`) |
|---|---|---|
| Run artifact | `Artifact(p, run, step, art)` + `/…` | — |
| Run prefix (TTL, run delete) | `Run(p, run)` | — |
| Template snapshot | `Snapshot(p, id)` + rel path | — |
| Upload file | `Upload(p, id)` + cleaned rel path | — |
| Step workspace | — | `OutputDir/work/` + `Run(p, run)` + `<step>` |
| Staged copy of a remote-store object (artifact cache) | — | `OutputDir/cache/` + the object's key |
| Built-in store | the same keys | `LocalStore.Root()` (unchanged) |

Workspaces and cache get the project so that project delete is the same
prefix on every root. Run ids are globally unique, so this is not needed
for uniqueness. The serving model directory (`modelDir`, `serving.model_dir`)
is removed with `from_uri` (§2.1). After that, a model on the host is either
the store path or the cache path. Notebook volume directories are runtime
objects keyed by volume id and deleted per volume. They are not storage
keys, and they do not change.

Sites it replaces (all removed in the same change):

| File:line | Today |
|---|---|
| `internal/pipeline/worker/agent/runner.go:93`, `:220`, `:329-330`, `:346-347`, `:369` | workspace/input dirs and `runID/step/artifact` |
| `internal/artifact/localresolver.go:79`, `:135`, `:145` | artifact key, cache dir, workspace dir |
| `internal/execplane/artifacts.go:50`, `:64`, `:71`, `:107`, `:241`, `:263`, `:276`, `:292` | list/delete/download, workspace |
| `internal/viewer/manager.go:204`, `:268` | viewer materialize |
| `internal/runlifecycle/runs.go:44` (`runWorkspaceDir`) | run workspace |
| `internal/template/handler.go:147`, `:197`, `:262`, `:514`, `:584` | snapshot prefix |
| `internal/projectcleanup/cleanup.go:181` | snapshot prefix |
| `internal/execplane/storage_admin.go:236-270` | upload prefix and key cleaning |
| `internal/app/piper.go:264-266`, `:1119-1124` (`modelDir`) | serving model dir |
| `internal/srcfetch/s3.go:79` | snapshot prefix read from YAML |

### 2. Inputs without raw locations (step 3, R2)

#### 2.1 Serving model reference

Today: `ModelRef{FromArtifact *ArtifactRef; FromURI string}`
(`internal/serving/types.go:96-101`). `resolveModelURI` downloads `s3://`/`http(s)://`
into `modelDir` or passes a `file://` path straight to the bind mount
(`internal/execplane/service_api.go:76-136`).

Target:

```yaml
spec:
  model:
    from_artifact: {pipeline: train, step: train, artifact: model, run: latest}  # run: latest | <run id>
    # or
    from_upload: resnet50   # the name of an upload in this project
```

- `ModelRef{FromArtifact *ArtifactRef; FromUpload string}`.
  `ModelService.Validate` requires exactly one of them. `from_upload` must
  be a valid upload name. `from_uri` is an unknown field under strict
  decoding.
- **An upload is a named, write-once folder** (P2: a later stage never
  re-reads live state of an earlier one). This is how model stores
  commonly work (MLflow run artifacts, W&B artifact versions, Hugging Face
  revisions, KServe `storageUri` prefixes): the stored unit is a folder,
  an archive is only a transfer format, and a stored unit never changes.
  - Table `uploads(project_id, id, name, file_count, size_bytes,
    created_by, created_at)`, PK `(project_id, id)`, `UNIQUE(project_id,
    name)`, FK to `projects` with `ON DELETE CASCADE`. The row is the only
    "this upload exists" fact. Name rule: one path segment,
    `[a-z0-9][a-z0-9._-]{0,127}`.
  - `POST /api/projects/{p}/uploads` is multipart: a `name` field and one
    or more file parts whose filename is the file's path inside the upload
    (a browser folder pick sends these paths). Each path passes
    `objectkey.CleanUploadPath`; a repeated path is 400.
  - Order: an existing name answers 409 at once
    (`upload <name> already exists; delete it or choose another name`).
    Otherwise the server generates the id, writes every file under
    `objectkey.Upload(p, id)` with `Put`, then inserts the row. A unique
    violation on insert (a concurrent upload of the same name) is the same
    409. Every writer writes under its own fresh id, so two uploads never
    mix files and no backend needs a create-if-absent primitive.
  - Limitation (recorded, not swept): files of an upload whose request
    failed or lost the name race stay under an id with no row. Nothing
    reads them, and project delete removes them with the project prefix.
  - `GET /uploads` (paged list), `GET /uploads/{name}` (row plus its file
    list), `GET /uploads/{name}/files/*path` (download), `DELETE
    /uploads/{name}` (row, then the id prefix). There is no route that
    changes an upload. The `/storage/objects…` routes and
    `UploadStorageObject`/`ListStorageObjects`/`OpenStorageObject`/
    `DeleteStorageObject` are removed.
  - Replacing a model means a new upload under a new name, or deleting the
    old one and uploading again; a new upload gets a new id either way.
  - A `from_upload` service serves the same bytes after Restart and k8s
    Pod recreation. If the upload is deleted, Restart fails with
    `upload <name> not found` (§7 A5).
- Both sources give the serving process the same shape: a folder at
  `$PIPER_MODEL_DIR`. No serving command unpacks anything.
- The resolver becomes `artifact.Resolve(ctx, projectID string, ref serving.ModelRef) (artifact.Model, error)`
  with `Model{RunID, Key string}`. `from_artifact`: `run: latest` →
  `RunRepo.GetLatestSuccessful(projectID, pipeline)`. An explicit id →
  `RunRepo.Get(projectID, id)`, where another project's id is not found.
  Key = `objectkey.Artifact(projectID, run, step, artifact)`. `from_upload`:
  `UploadRepo.GetByName(projectID, name)` → `objectkey.Upload(projectID, id)`,
  `RunID` empty. Both keys name a folder.
- Removed: `resolveModelURI`, `modelDir`, `serving.model_dir` (config,
  `config/piper.yaml:91`), `artifact.TargetS3`, `Resolved.S3URI`/`RemoteURI`,
  and the k8s driver's use of `S3URI` as `PIPER_MODEL_DIR`
  (`internal/serving/dispatch/localdriver/k8s/driver.go:169-172`). The k8s serving
  driver always fetches through its init container. Until step 5 it does
  this with today's storage URL. In step 5, where the bytes come from moves
  into `planAccess` (§6).
- UI: `DeployForm.tsx` gets a "Model source" choice: *Pipeline artifact*
  (today's fields) or *Upload*, a select over `GET /uploads`.
  `features/serving/editor.ts` emits `from_upload: "<name>"`.
  `editor.test.ts` covers both shapes. The storage page's
  `UploadedObjectsSection` becomes an uploads list: New upload (name plus
  a folder or file pick), a read-only file list per upload with download,
  and delete per upload. It shows the 409 message as the upload error.
  `openapi.yaml` and `openapi.gen.ts` drop `from_uri` and the
  `/storage/objects` routes and add the uploads routes.

#### 2.2 Step sources

Today: `Run.Source` is `git|s3|http|local` with `url` and `snapshot_prefix`
(`internal/pipeline/spec.go:212-225`). `srcfetch.New` selects
`GitFetcher|S3Fetcher|HTTPFetcher|LocalFetcher` (`internal/srcfetch/source.go:17-29`).
Template Run/Sweep/Deploy rewrite `source: local` → `source: s3` +
`snapshot_prefix: snapshots/<id>/` into the YAML (`internal/template/handler.go:563-591`).

What `local` means today: `CommandExecutor` resolves `run.path` against the
step's workspace (`internal/pipeline/executor/command.go:49-54`), which is
`OutputDir/<run>/<step>` on baremetal and `/piper-outputs/<run>/<step>`
inside a docker/k8s container. That directory is empty on all three
runtimes. A raw-YAML run with `source: local` and a `path` therefore fails
at exec time with a missing file. Only the template rewrite gives `local`
a meaning.

Target:

- `run.source` is `git` or `local` (empty = `local`). `run.url`,
  `run.snapshot_prefix` and the values `s3`, `http`, `https` are removed.
  Strict decoding rejects the two fields, and `Pipeline.Validate` rejects
  the values.
- `local` means "this run's template snapshot", on every runtime.
  `pipeline.UsesSnapshot(pl) bool` (any step with `local`/empty source and
  a `run.path`) is the one predicate. Template submit (volume required),
  `runlifecycle.StartRun` and schedule create all use it.
- **Reference by ID.** `runs` gains `template_version_id` (migration
  `00053_template_references`, sqlite + postgres).
  - `runlifecycle.StartRunOptions` gets `TemplateVersionID`.
  - `memberclient.SubmitRunRequest` and `SubmitSweepRequest` carry exactly
    one of `YAML` or `TemplateVersionID`.
  - When `TemplateVersionID` is set, `StartRun` loads the version through a
    new dep, `TemplateVersions func(ctx, projectID, id string) (*template.Template, error)`,
    which is `template.Repository.Get`. The run's `pipeline_yaml` is the
    version's YAML verbatim. That is the immutable value handed off, and it
    stays readable after the version is deleted.
  - The queue receives `SourceSnapshot = objectkey.Snapshot(project, t.SnapshotID)`,
    or `""` when the version has no snapshot.
  - A raw run with `UsesSnapshot` true answers 400
    `run uses source: local; run it from a pipeline template version`.
- `proto.Task` gains `SourceSnapshot string`, a server-set key prefix that
  is never in YAML. The queue's positional `AddWithEnv`/`RecoverWithEnv`
  tail becomes `queue.RunInput{ProjectID, Pipeline, DAG, RunID, OutputDir, Vars, Params, EnvByStep, SourceSnapshot}`.
  Rerun, Retry and recovery (`internal/runlifecycle/runs.go:290-392`,
  `recovery.go:69`) re-derive `SourceSnapshot` from the run's
  `template_version_id`. A deleted version answers
  `template version <id> no longer exists`.
- Agent: `srcfetch` keeps `GitFetcher` and adds
  `SnapshotFetcher{Store, Key}` (`storage.DownloadDir(Key, fetchDir)`, entry
  `fetchDir/run.path`). `S3Fetcher`, `HTTPFetcher`, `LocalFetcher`,
  `Config.StorageURL/StorageToken` and `App.SourceConfig` are deleted.
  `CommandExecutor` fetches for `git`, and for `local` with a path.
- Template handler: `rewriteLocalSources`, `storageBackendMismatch` and the
  `metadata.name` rewrite are deleted. The stored version YAML already has
  `metadata.name == t.Name`, because submit takes the name from it.
  `triggerRun`, `sweep` and `deploy` pass `t.ID`.
- **Schedules.** A schedule holds exactly one of `template_version_id` or
  `pipeline_yaml`. Template deploy stores only `template_version_id`. The
  fire and backfill paths (`internal/runlifecycle/schedule.go:47`, `:171`)
  start with `TemplateVersionID`. Raw schedules (`POST /schedules`) are
  rejected by `UsesSnapshot`.
- **The schedule's reference is a foreign key.** Migration `00053` also
  rebuilds `schedules` so that `template_version_id` is nullable (NULL for
  raw schedules) with
  `FOREIGN KEY (project_id, template_version_id) REFERENCES pipeline_templates(project_id, id)`
  (default `NO ACTION`). A project delete still cascades both tables in
  one statement. Deleting a version that a schedule references fails in
  the database. `Templates.Delete` returns it as `template.ErrVersionInUse`,
  and the handler answers 409 naming the schedule
  (`schedule.Repository.FindByTemplateVersion`, used only for the message).
  The schedule list scan and the
  `strings.Contains(sc.PipelineYAML, snapshotRef)` check
  (`internal/template/handler.go:249-275`) go.
- **Runs keep their YAML.** `runs.template_version_id` is not a foreign
  key: a run outlives its version. Rerun or recovery of a run whose
  version is gone fails with `template version <id> no longer exists`.

### 3. Ownership in repositories (step 4)

Every method on a project-owned resource takes `projectID`, and its SQL has
`WHERE project_id=? AND …`. Another project's id returns `nil`/`ErrNotFound`.

| Today | Target |
|---|---|
| `notebook.VolumeRepository.Get/SetStatus/SetWorkDir/SetRuntimeID/Delete(ctx, id…)` (`internal/notebook/volume.go:29-43`) | `(ctx, projectID, id, …)`. Callers drop their `vol.ProjectID == …` comparisons (`internal/template/handler.go:136-140`, notebook handler) |
| `viewer.Repository.Get/UpdateStatus/Delete(ctx, id…)` (`internal/viewer/repository.go:7-15`) | `(ctx, projectID, id, …)`. `Manager.Stop(ctx, projectID, id)`. `ListExpired` returns rows that carry `ProjectID` |
| `runlifecycle.Manager.CancelRun/RerunRun/RetryStep/BackfillSchedule/DeleteRun(s)WithArtifacts` read the project from `ctx` (`runs.go:284-412`, `schedule.go:34`) | take `projectID` explicitly. Same for `App.*` (`serve.go:713-735`) and the root API (`piper.go:83-103`) |
| `piperArtifacts.List/ServeDownload(…, runID…)` (`serve.go:890`, `:952`) | `(ctx, projectID, runID, …)`. Keys come from `objectkey.Artifact(projectID, …)` |
| `run.Repository.ExistingIDs(ctx, ids)` | deleted, with the orphan sweep (§4) |
| `project.Repository.SetOwner` | deleted (§5) |

Repository methods without `projectID` that remain are writes of a struct
that carries `ProjectID` (`Create`, `Upsert`, `SetRuntime`) and
installation-wide background scans (`ListDue`, `PurgeHistoryBefore`,
outbox claims). Neither takes a request-supplied id.

**A7 closed structurally.** The download key is
`objectkey.Artifact(projectID, runID, step) + "/" + rest`, with `projectID`
from the route. Another project's run id names a key under the caller's
own prefix, which does not exist, so the answer is 404. No run→project
comparison is involved. `localMemberClient.ServeArtifact` also calls
`requireRun` (`memberclient_local.go:208`), the existing rule that run
sub-resources answer 404 for an unknown run, so that List and Download
agree. The Member router's direct artifact route
(`internal/app/member_project.go:41-49`) uses the same call. Viewer `Open`
and serving `from_artifact` are closed the same way.

### 4. Removals enabled by ownership (step 4)

- **R3 storage-change stamps.** Delete `runs.storage_backend` and
  `pipeline_templates.storage_backend` (migration `00055_drop_storage_backend`,
  sqlite + postgres, `DROP COLUMN`). Also delete `storageIdentity`
  (`internal/app/settings.go:5-66`), `App.storageIdentity`,
  `runStorageBackend`/`storageBackendMismatch`/`writeStorageBackendMismatchJSON`
  (`artifacts.go:310-361`), `memberclient.ErrStorageBackendMismatch` and
  `ErrorCodeStorageBackendMismatch` (`internal/memberclient/errors.go`,
  `client.go:30-40`, G12), `viewer.Manager.SetStorageDiagnostics`, the
  `StorageIdentity` deps (`runlifecycle`, `template`), and the handler
  branches in `internal/pipeline/run/handler.go:93`, `internal/serving/handler.go:103`
  and `internal/viewer/handler.go:57`. That is about 119 non-test references in
  23 files. The rule that replaces them: changing `storage.url` means the
  old objects are gone, and reads answer 404.
- **`storage.disabled` and the store-less read paths.** Removed:
  - the `storage.disabled` key (`internal/app/config.go:253`,
    `cmd/piper/commands/config.go:122`, `resolveStorageURL`'s first branch,
    `settings.go:100`);
  - `listArtifactsLocal` and `downloadArtifactLocal`
    (`internal/execplane/artifacts.go:46-104`, `:291-308`);
  - `viewer.Manager.materializeLocal` (`internal/viewer/manager.go:262`);
  - the resolver's workspace branch (`localresolver.go:145`).

  `app.New` fails when `storage.Open` fails instead of logging and running
  with no store (`piper.go:395-398`, `p.storageErr`). Every artifact read
  then has one form: the store.
- **Orphan sweep.** Delete `cleanupOrphanArtifacts` (`artifacts.go:178-230`,
  `piper.go:713-778`), the `orphan_artifacts` retention job (`piper.go:505`)
  and the `OutputDir` exclusion list in the storage playbook. Every local
  path now has an owner that deletes it: run TTL/run delete removes
  `work/` + `Run(p, run)`, and project delete removes the project prefixes.
- **Template submit rollback.** The write order is the commit rule:
  allocate the version (`NextVersion`, or reject an explicit
  `metadata.version` that exists) → upload under
  `objectkey.Snapshot(p, newID)` → `Templates.Create`. The row is the commit
  point. Both delete-on-failure blocks (`internal/template/handler.go:144-155`,
  `:194-203`) go. A failed submit may leave unreferenced objects under
  `projects/<p>/snapshots/<id>/`. Nothing can reference them, and project
  delete removes them. This limitation is recorded in the deletion
  playbook. `snapshot_id` is empty when the pipeline has no local-source
  steps.
- **Stop status restore (serving and notebook) and A6.** Stop calls the
  driver first and writes status only after the driver succeeds, so a
  driver failure leaves the row as it was and nothing needs restoring.
  - `serving.Manager.Stop`: `stopped` → no-op; `driver.Stop` (error →
    return, status untouched); a `failed` service keeps `failed` and its
    reason; otherwise `SetStatus(stopped)`. `StatusStopping` is deleted from
    serving: it only existed for the length of one synchronous call.
  - `notebook.Manager.Stop`: `stopped`/`stopping` → no-op; `driver.Stop`
    (error → return); then the new `Repository.MarkStopping(ctx, projectID, name)`,
    which is
    `UPDATE … SET status='stopping', reason='' WHERE project_id=? AND name=? AND status IN ('provisioning','starting','running')`.
    It is the same status-guarded write as `FinishRun`. A6 follows from the
    guard: `failed` is not a live status, so Stop of a failed notebook
    cleans up the runtime and keeps `failed` and its reason. A driver that
    already reported `stopped` is not overwritten either.
  - Tests `TestManagerStopRestoresObservedStateOnDriverFailure` and
    `TestManager_Stop_DriverFailureRestoresObservedStatus` become "driver
    failure leaves status unchanged". A notebook test asserts A6. This lands
    in step 4 because it is the same function; step 8 keeps A3 (A5 lands in S3a).
- **Project delete = rows + prefixes**, done by the owning installation (§5):
  1. `projectcleanup.CleanupLiveResources`: cancel non-terminal runs, delete
     notebooks and released volumes, delete services, and stop viewers
     (new). It no longer deletes runs one by one, and
     `cleanupTemplateSnapshots` is deleted.
  2. `stats.PurgeProject`.
  3. `storage.DeletePrefix(store, objectkey.Project(p))` (new helper:
     recursive `List` + batched `Delete`).
  4. `os.RemoveAll` of `LocalPath(OutputDir/work, Project(p))` and
     `LocalPath(OutputDir/cache, Project(p))`.
  5. `repos.Project.Delete(p)`: FK `ON DELETE CASCADE` removes every
     project-owned row. `viewers` gains that FK (migration `00056_viewers_project_fk`,
     table rebuild as in `00047`). The two history tables keep no FK
     ([ADR 0002](../decisions/0002-no-general-soft-delete.md)).

### 5. Remote project lifecycle (step 4)

- **One delete RPC.** `memberclient.Client.PurgeProjectStats` is replaced by
  `DeleteProject(ctx, auth, ref) error`, which runs §4 steps 1–5 on the
  Member that owns the project. This changes
  [contract-member-rpc](../architecture/components.md#contract-member-rpc):
  `membertunnel.MethodDeleteProject`, dispatch, remote, and routing
  (`routing.go:148` today). The Home's `WithBeforeDelete`
  (`internal/app/serve.go:236-249`) becomes only
  `member.DeleteProject(ctx, adminAuth, ref)` for the owner. It no longer
  runs `CleanupProjectLiveResources` against the Home's own database for a
  remote project. An unreachable Member answers 503 and the delete aborts.
  The Home then deletes its directory row, which is a no-op when the Local
  Member already deleted the same row in the shared database
  (`DELETE … WHERE id=?`). One rule: the owner deletes everything it owns,
  including its own `projects` row, and the Home deletes the directory
  entry.
- **Owner fixed at creation.** The owner is chosen once, in `POST /projects`
  (`owner_member_id`, already required by `ProjectCreatePage.tsx:28`; the
  default is `member-local`). It never changes afterwards.
  - Deleted: `home.projects` (`cmd/piper/config` schema and validation
    `validate.go:128-149`, `config/piper.yaml:182`), the startup re-apply
    loop (`cmd/piper/commands/server.go:145-149`) and the default from it
    (`:130-133`), `federation.Service.SetProjectOwner`, its repository
    method, `project.Repository.SetOwner`, and the root
    `Piper.SetProjectOwner` (`piper.go:172`).
  - Moving a project is delete + create plus the explicit copy of ADR 0007.
    G3 is closed by removing the operation.

### 6. Access path (step 5)

New package `internal/access`, the `planAccess` owner. It replaces
`taskStorageForDirectRuntime` (`internal/pipelinedispatch/docker.go:175-188`),
`taskStorageForK8sRuntime` (`internal/k8sruntime/pipeline/runtime.go:192-205`),
the serving k8s rewrite (`internal/serving/dispatch/localdriver/k8s/driver.go:231-237`),
`localResolver.resolveLocal`'s path/cache choice (`localresolver.go:113-146`),
`queue.SetStorageConfig` + `Task.StorageURL/StorageToken`
(`internal/queue/queue.go:251-258`, `:349-350`, `:420-421`), and
`k8sDriver.WithStorage` (`piper.go:416-418`).

```go
type Config struct {
    Runtime     string        // runtime.type
    WorkloadURL string        // runtime.workload_url (docker, k8s)
    Key         []byte        // server.workload_key
    Store       storage.Store
    StoreURL    string        // server-side storage URL incl. injected credential (baremetal only)
    StoreToken  string        // storage.token (baremetal + http backend only)
    WorkRoot, CacheRoot string // OutputDir/work, OutputDir/cache
    Projects    project.Repository // created_at for the token
}
func New(cfg Config) (*Planner, error)

type Access struct{ StorageURL, Token string }     // = proto.Access, written into the task / Secret file
type StepPlan struct{ Access Access; InputDir, OutputDir string }
type ModelPlan struct {
    HostDir string                                  // baremetal: PIPER_MODEL_DIR; docker: read-only mount source
    Fetch   *struct{ Access Access; Key string }    // k8s: init container fetches Key into an emptyDir
}
func (p *Planner) Step(ctx context.Context, projectID string) (StepPlan, error)
func (p *Planner) Model(ctx context.Context, projectID string, m artifact.Model) (ModelPlan, error)
func (p *Planner) Token(ctx context.Context, projectID string) (string, error)
func (p *Planner) Authorize(r *http.Request) (projectID string, err error)
func (p *Planner) RegisterStore(r gin.IRoutes)       // /store
```

| | baremetal | docker | k8s |
|---|---|---|---|
| `StepPlan.Access` | `{StoreURL, StoreToken}`: the server's own store (`file://` root or the s3/http URL) | `{WorkloadURL+"/store", Token(ctx, p)}` | same as docker |
| Delivery | task file `0600` under `OutputDir/.results` (exists) | task file `0600` copied into the container (exists, `docker/driver.go:399`) | the per-task Secret volume (exists, `k8slauncher/launcher.go:492-551`) |
| `InputDir`/`OutputDir` | `WorkRoot` | `/piper-inputs`, `/piper-outputs` (moved from `pipelinedriver` constants) | same |
| `ModelPlan` | `HostDir`: `LocalStore.Root()/key`, or a staged copy at `LocalPath(CacheRoot, key)` | same `HostDir`, bind-mounted read-only at `/piper/model` | `Fetch{Access: {WorkloadURL+"/store", Token(ctx, p)}, Key}` |

- **No credential on argv.** `proto.Task` gains `Access` and drops
  `StorageURL`/`StorageToken`. `agent.BuildAgentExec` drops `--storage-url`
  and `--storage-token` (`internal/pipeline/worker/agent/exec.go:47-52`).
  `runEmbeddedAgentExec` (`internal/app/agent_exec.go:30-60`) reads
  `task.Access`. Dispatch backends call `Planner.Step(ctx, task.ProjectID)` and
  set `task.Access`, `ExecSpec.InputDir` and `ExecSpec.OutputDir` before
  `Driver.Start`. `ExecSpec.StorageURL/StorageToken` are deleted.
- **Project token.** The token is bound to the project's creation, not
  only its id:
  `"ppt1." + p + "." + base64url(HMAC-SHA256(workload_key, "piper/project-token/v1\x00" + p + "\x00" + created_at))`,
  where `created_at` is the installation's own `projects.created_at`
  (`internal/project/model.go:21`) in RFC 3339 UTC with nanoseconds. The value is
  already stored and immutable, so no new state is added. A re-created
  project with the same id gets a new `created_at`, so tokens of the
  deleted project are rejected.
  - Project ids match `^[a-z0-9][a-z0-9-]{0,62}$` (`internal/project/handler.go:17`),
    so `.` cannot be ambiguous.
  - `Token(ctx, p)` reads the row when a plan is built. `Authorize` splits
    the token, reads `projects.created_at` for `p` (an unknown project →
    401), recomputes the MAC and compares it in constant time. Both read
    through a `project.Repository` passed in `access.Config.Projects`.
  - On a Member, the row is the Member's own `projects` row (written by
    `CreateProject` before the Home lists the project; S6b): each
    installation issues and verifies its own tokens.
- **The key.** `server.workload_token` becomes `server.workload_key`. It is
  generated into `.server-secrets.yaml` exactly as today
  (`cmd/piper/config/server_secrets.go:87-95`), but always: also in trusted
  mode and member mode, because workload isolation does not depend on user
  auth. The key never leaves the server, and no new config key is added.
  Rotating it invalidates every project token, which is the remedy after a
  suspected leak.
- **`/store`** is registered when `runtime.type` is docker or k8s, for every
  backend (today only for `LocalStore`, `serve.go:513-560`). It serves
  `PUT`/`GET /store/*key` and `GET /store/?list=1&prefix=…` with
  `objectkey.ProjectOf(key or prefix) == Authorize(r)`, else 403. Bodies
  stream through `Store.Put(ctx, key, r.Body, r.ContentLength)` /
  `io.Copy(w, Store.Get)`, and the blob-route body-limit exemption
  (`serve.go:53`) stays. `DELETE` is removed, because no workload deletes
  objects (agent and artifact-download use Put/Get/List). `workloadTokenMiddleware`
  is deleted. Large-artifact performance with s3 is changed inside
  `Planner`, for example presigned redirects, and only if measured (D3).
- **`runtime.workload_url`** is one key, `Config.Runtime.WorkloadURL`,
  replacing `Runtime.K8s.WorkloadURL` and `Runtime.Docker.WorkloadURL`
  (`internal/app/config.go:212-228`; `cmd/piper/config/schema.go:97`, `:108`).
  It is required for docker and k8s whatever the backend, validated once in
  `app.Config.Validate`. The second copy in `cmd/piper/config/validate.go:190`, `:208`
  is deleted.
- **k8s Secrets.** The token rides in the existing per-task Secret, which
  is owned by its Job and deleted with it. No per-project Secret means no
  lifecycle across namespaces. Serving gets one Secret per service, renamed
  `piper-svc-<hash>-access` and mounted as a file only into the
  `artifact-download` init container (`/piper-access/access.json`, read
  with `--access-file`). This replaces the `PIPER_STORAGE_*` env from
  Secret (`k8s/driver.go:259-263`). Shared namespaces raise one concern: a
  user `pod_template` could mount another task's Secret by name. Every
  Secret Piper creates starts with `piper-` (task Secrets already do,
  `jobName`). `manifest.DriverK8sSpec.Validate` rejects a `pod_template`
  that references a Secret named `piper-*` in `volumes[].secret`,
  `projected.sources[].secret`, `env[].valueFrom.secretKeyRef` or
  `envFrom[].secretRef`. It also rejects `hostPath` volumes, which reach
  node files outside the project. A workload's ServiceAccount stays with
  cluster RBAC, outside the guarantee (ADR 0007 §4), and the docs say so.
- **`/metrics`** accepts `Authorization: Bearer <server.metrics_token>`, a
  new generated secret in `.server-secrets.yaml`, or a system-admin session
  on the Home (`metricsAuth`, `serve.go:632`). It never accepts a storage
  token.
- **Member workload listener.** `registerWorkloadRoutes(r)` mounts
  `/store`, `/metrics` and `/health`. The Home calls it on its main router.
  In member mode, `runMemberMode` also serves a router with only these
  three routes on `server.http_addr`, with `server.tls` as on the Home. No
  new key. Member workloads use the Member's own `runtime.workload_url`
  and a token from its own `workload_key`.
- **Baremetal.** It gets the server's own store and no token (§3.3 of the
  overview). `app.New` logs once at startup:
  `slog.Warn("baremetal runtime: workloads run as the server's OS user; projects are not isolated from each other (ADR 0007)")`.

### 7. Hand-offs (step 8)

- **A3 run pinned at deploy.** `services.run_id` already exists
  (`internal/serving/model.go:20`) and is written from the resolved run.
  - `App.deployService(ctx, projectID, yaml, pinnedRunID string)`. Empty
    means resolve the YAML's `run`.
  - `POST /services` (redeploy) passes `""` and so re-resolves `latest`.
  - `RestartService` passes `rec.RunID` (`service_api.go:147-157` today
    re-resolves).
  - `on_success.deploy` (`internal/runlifecycle/recovery.go:21-45`) passes
    the finished run's id with the stored YAML unchanged, and no longer
    re-marshals it with `yaml.Marshal`.
  - k8s Pod recreation re-fetches the key stored in the service's Secret,
    which is the same run.
  - The unused `serving.Manager.Restart` and `SetYAML` (`manager.go:229-249`)
    are deleted.
  - Done in S7a (as built there).
- **A5 existence before deploy.** It lands early, in S3a, with the new
  resolver: the deleted-upload error of §2.1 needs it.
  - `artifact.Resolve` ends with a `store.List` of the key. A `from_artifact`
    needs at least one object under `key + "/"`. A `from_upload` needs the
    `uploads` row.
  - Otherwise it returns `artifact.ErrModelNotFound`, as
    `model <pipeline>/<step>/<artifact> of run <id> not found` or
    `upload <name> not found`.
  - `createService` and Restart answer 400 with that message.
  - It is one check for every runtime, and it runs before `Manager.Replace`
    stops the running version.
- **A6**: §4.

### 8. Federation

| Section | Home | Member |
|---|---|---|
| 1 Names | Builds only upload keys for local projects | Builds every key of the projects it owns, in its own store |
| 2 Inputs | Relays; validates nothing project-specific | Schema, `UsesSnapshot`, template-version lookup |
| 3 Repositories | `run.Handler` passes the ref's `ProjectID` in every typed RPC (already does) | `localMemberClient` passes `ref.ProjectID` into every App call, never `ctx` |
| 4 Removals | — | Same removals; runs `DeleteProject` |
| 5 Lifecycle | Owner fixed at create; `BeforeDelete` → `DeleteProject` | Deletes rows, prefixes and its `projects` row |
| 6 Access | `/store`, `/metrics`, `/health` on the main router | Workload listener on `server.http_addr`; own `workload_key`, `metrics_token`, `workload_url` |
| 7 Hand-offs | — | Pin, existence check |

Boundary e2e topology (overview §8 step 10): a Home (baremetal, Local
Member) plus one docker Member with the built-in store, both in CI. Project
A is on the Member and project B is local. The test runs notebook →
template → run → serve, then Restart and checks the run id is unchanged.
B's run, template, volume and viewer ids through A's routes on the Home
→ 404. A step in A that `PUT`s and `GET`s `projects/B/…` through the
Member's `/store` → 403. Deleting A empties the Member's rows and
`projects/A/` and its `work/` and `cache/` prefixes.

## Tree nodes changed

- [storage](../architecture/components.md#storage): owns `internal/objectkey`
  and `internal/access`. `/store` is for every backend and project-scoped.
  [storage playbook](../playbooks/backend/storage.md): key layout, local
  roots `work/`, `cache/`, the token rules, the commit order for objects
  before rows, write-once uploads (fresh id prefix, row last), a store that is
  always required, and the "change `storage.url` → 404" rule. Removed:
  the `OutputDir` exclusion list, the stamp check, the "three places"
  rule and the store-less paths.
- [pipelines-templates](../architecture/components.md#pipelines-templates):
  owns `projects/<p>/snapshots/`; no YAML rewrite. [pipelines playbook](../playbooks/backend/pipelines.md):
  the "Stored pipelines and templates" bullets are replaced by "runs
  reference a version by id". The step contract adds `SourceSnapshot` and
  `Access` to the task file.
- [pipelines-agent](../architecture/components.md#pipelines-agent): writes
  `projects/<p>/runs/…` through `objectkey`; reads storage only from
  `task.Access`.
- [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle):
  owns `runs.template_version_id`; workspaces under `work/projects/<p>/`.
- [serving](../architecture/components.md#serving): `from_upload`, pinned
  run, the Stop rule. [serving playbook](../playbooks/backend/serving.md):
  Stop and model-location bullets rewritten.
- [notebooks](../architecture/components.md#notebooks): `MarkStopping`.
  [notebooks playbook](../playbooks/backend/notebooks.md): the Stop
  bullet; A6 is no longer a gap.
- [viewers](../architecture/components.md#viewers): project-scoped
  repository; FK to projects; stopped on project delete.
- [retention-deletion](../architecture/components.md#retention-deletion):
  no `orphan_artifacts` job; project delete as in §4.
  [deletion playbook](../playbooks/backend/deletion.md): project delete =
  rows + prefixes, and the unreferenced-snapshot limitation.
- [federation](../architecture/components.md#federation): `DeleteProject`;
  no `home.projects`; Member workload listener. [federation design](federation.md):
  G1–G4 and G12 closed; Routing table gains the Member listener.
- [api](../architecture/components.md#api): `registerWorkloadRoutes`;
  `server.workload_key`, `server.metrics_token`.
- Contracts: [contract-store](../architecture/components.md#contract-store),
  [contract-step](../architecture/components.md#contract-step),
  [contract-manifest](../architecture/components.md#contract-manifest)
  ([manifests playbook](../playbooks/backend/manifests.md): ModelService
  sources, step sources, `pod_template` Secret rule),
  [contract-member-rpc](../architecture/components.md#contract-member-rpc),
  [contract-db](../architecture/components.md#contract-db).
  [runtime-drivers](../playbooks/backend/runtime-drivers.md): access comes
  only from `Planner`.
- [Shared writers](../architecture/components.md#shared-writers-known):
  the `snapshots/<id>/` row disappears (the key is built only in
  `objectkey`). The `<run>/…` row loses `/store` DELETE and the orphan
  sweep.
- [overview](../architecture/overview.md): the **Today** notes in §2.1,
  §2.2, §3.1–§3.3 and the rows of §4 closed by each slice are removed in
  that slice.

## State: new or changed owners

| State | Owner | Parent / name | Readers |
|---|---|---|---|
| Storage keys | `internal/objectkey` (builds); writers as today | `projects/<p>/…` (§1) | `/store` scoping (`ProjectOf`) |
| `runs.template_version_id` | pipelines-lifecycle (`StartRun`) | `(project, run)` | Rerun, Retry, recovery |
| `schedules.pipeline_yaml` XOR `template_version_id` | schedule handler, template deploy | `(project, schedule)` | scheduler fire, backfill |
| `uploads` row (new) | uploads handler (`internal/app`) | `(project, id)`, unique name | serving resolver, uploads routes |
| `services.run_id` (existing) | `serving.Manager.Replace` | `(project, service)` | Restart |
| `server.workload_key`, `server.metrics_token` | `cmd/piper/config` secrets | installation | `internal/access`, `metricsAuth` |
| Local `work/`, `cache/` | pipelines-lifecycle (work), `internal/access` (cache) | `…/projects/<p>/…` | agent, viewers, serving |

No new second writer. `projects` loses the `SetProjectOwner` writer.

## Interfaces changed

- contract-manifest: ModelService `from_upload`; step `source: git|local`;
  removed `from_uri`, `run.url`, `run.snapshot_prefix`; `pod_template`
  Secret rule. Defined in the manifests playbook.
- contract-step: task file gains `access`, `source_snapshot`; argv loses
  `--storage-*`. Defined in the pipelines playbook.
- contract-store: `/store` with a project token; no DELETE. Defined in the
  storage playbook.
- contract-member-rpc: `DeleteProject` replaces `PurgeProjectStats`;
  `SubmitRun`/`SubmitSweep` gain `template_version_id`; run calls carry
  the project only in `ref`. Defined in `internal/memberclient`.
- contract-rest: `POST /projects` owner immutable; run detail exposes
  `template_version_id`; `storage_backend_mismatch` code gone; upload to an
  existing name → 409; uploads routes replace `/storage/objects`; deleting a template version a schedule references
  → 409. Defined in `openapi.yaml`.

## Interactions with existing features

- [x] Project scoping: every key and local path is under `projects/<p>/`;
      every repository takes `projectID`; route boundary test.
- [x] Deletion / cascade: run delete = `Run(p, run)` prefix + work dir;
      project delete per §4/§5; `viewers` gains its FK.
- [x] Status machines: serving `stopping` removed; notebook `stopping`
      written only by `MarkStopping` (guarded). No new writer.
- [x] Runtimes: §6 table; recovery re-derives `SourceSnapshot` from the
      run row; serving Pod recreation re-reads the same Secret.
- [x] Retention: run TTL and artifact TTL delete `Run(p, run)`; the cache
      is bounded by project delete and run TTL (it shares the run key).
- [x] Auth / roles: unchanged roles; workloads get a project token instead
      of the installation token or s3 keys.
- [x] Storage backend: built-in, `file://`, `s3://` and `http(s)://` all go
      through `/store` from containers; baremetal uses the store directly.
- [x] Remote Member: §8.

## Conflicts with principles and ADRs

None. ADR 0007 decisions 1–3 and 5 are implemented. Its "server key is
already per installation" is `server.workload_key`, the existing generated
secret, renamed for its only remaining purpose. ADR 0005 and 0009 are
unchanged. ADR 0006: the Home still dispatches no workloads across
installations; `DeleteProject` is a management call. Every slice removes
the old path in the same change (P5).

## Alternatives

- **Keep `snapshot_prefix` as a server-only field** (rejected by strict
  decoding but set internally). Rejected: an internal value would still
  ride in stored YAML, and every reader would have to know it.
- **Record `snapshot_id` on the run.** Rejected: the same value would be
  stored twice. The version id references it, and versions are immutable.
- **Per-project k8s Secret.** Rejected: it needs create/delete across every
  allowed namespace. The per-task Secret already exists and is
  garbage-collected with its Job.
- **Token derived from `auth_signing_key`.** Rejected: Members and trusted
  mode have no signing key (`cmd/piper/commands/config.go:170-180`).
- **A separate Member listener config key.** Rejected: `server.http_addr`
  is unused in member mode.
- **Notebook Stop without a `stopping` write.** Rejected: k8s scale-down
  takes seconds, and the UI needs the state. The guarded write costs one
  SQL clause.

## Test plan

Per slice in the next section. Plus: repository suites
(`internal/store/repotest`) for every changed signature; `go test ./...`;
golden e2e per runtime; Playwright for the serving form; the
[adversarial QA pass](../playbooks/qa/adversarial-qa.md) on steps 4 and 5.

## Rollout notes

ADR 0008 applies: start fresh, with no data migration. Schema migrations:
`00053_template_references`, `00054_uploads`, `00055_drop_storage_backend` and
`00056_viewers_project_fk`. Config changes:

- Removed: `home.projects`, `serving.model_dir`, `runtime.docker.workload_url`,
  `storage.disabled`.
- Renamed: `server.workload_token` → `server.workload_key`.
- Added: `server.metrics_token`, generated.
- Changed: `runtime.workload_url` is now required for docker and k8s with
  any backend.
- `deploy/k8s/server.yaml:59` and `server-secret.example.yaml` change with
  the rename.

## Implementation slicing

Each slice is one PR with its checks. Within a step the order is fixed
unless marked independent.

**Step 3**
- **S3a Serving sources.** Status: done. Files: `internal/serving/types.go`,
  `internal/execplane/service_api.go`, `internal/artifact/*`,
  `internal/serving/dispatch/localdriver/k8s/driver.go`, `internal/app/piper.go`
  (`modelDir`), config, `frontend/src/features/serving/*`, `openapi.yaml`.
  Also write-once uploads: migration `00054_uploads`, an `UploadRepository`
  (sqlite, postgres, repotest), `internal/execplane/storage_admin.go` (routes
  replaced), `features/storage`. A5 (§7) and A8 land here; A11 goes with
  `modelDir` (removed). Checks:
  - manifest test that `from_uri` is rejected;
  - a `from_upload` deploy test on baremetal and docker;
  - an explicit `run:` of another project → 400 not found (A8);
  - a second upload with the same name → 409; a path with `..` or a
    repeated path → 400; repotest for the unique name and the cascade;
  - deleting a referenced upload → Restart answers 400 `upload … not found`;
  - a missing artifact → 400 before the running version is touched.

  As built: the not-found sentinel is `serving.ErrModelNotFound`
  (`internal/artifact` imports `internal/serving` for `ModelRef`, so the driver
  types `ModelTarget` and `ResolvedModel` moved to `internal/serving` as well);
  routes live in `internal/execplane/uploads.go`; the multipart `name` field must
  precede the files. Limitations: `Resolve` needs a store, so
  `storage.disabled` cannot serve until S4b; a failed delete of the upload
  prefix after the row is gone is logged and left for project delete; a
  failed upload request leaves its partial objects until project delete.
  `$PIPER_MODEL_DIR`, `${PIPER_MODEL_DIR}` and `$(PIPER_MODEL_DIR)` (and
  `PIPER_SERVICE_NAME`) in `run.command` are expanded by all three runtimes
  (baremetal, docker, k8s) against the env the workload gets.

  Independent of S3b.
- **S3b Step sources and template references.** Status: done. Files: `internal/pipeline/spec.go`,
  `internal/srcfetch`, `internal/pipeline/executor`, `internal/template/handler.go`,
  `internal/runlifecycle/{runs,schedule,recovery}.go`, `internal/queue`,
  `internal/proto/types.go`, `internal/memberclient/dto.go`,
  `internal/schedule/handler.go`, `internal/pipeline/run/model.go`, store run and
  schedule repos, migration `00053`. Checks:
  - schema test that `snapshot_prefix`, `url` and `source: s3|http` are
    rejected;
  - raw run or schedule with `local` → 400;
  - template Run, Sweep, Deploy and Rerun fetch the snapshot (e2e docker);
  - deleting a template version → rerun fails with the named error;
  - deleting a version a schedule references → 409 naming the schedule
    (repotest proves the database enforces it);
  - project delete with both still succeeds.

**Step 4**
- **S4a R3 removal.** Status: done. Files: the 23 files in §4 plus migration `00055`.
  Check: grep in CI finds no `storage_backend|StorageIdentity|BackendMismatch`.
  First, because removal shrinks S4b.

  As built: openapi had no `storage_backend_mismatch` code, so only the Go
  handlers changed. The rule "changing `storage.url` → 404" is in the
  storage playbook. The grep runs in `make lint` (migrations and docs
  excluded: `00043` added the columns and `00055` drops them).
- **S4b `objectkey` (A1, A11) and removal of `storage.disabled`.** Files:
  the sites in §1, `internal/storage` (`DeletePrefix`), the store-less read paths
  and config in §4. Check: CI lint (a script in `Makefile lint`, run by CI)
  that fails on `"projects/"`, `"/runs/"` or `"snapshots/"` string literals
  and on `filepath.Join(…OutputDir…, …RunID…)` outside `internal/objectkey`.
  Also unit tests for each constructor and for `ProjectOf`.

  Status: done. As built:
  - `objectkey` also has `CheckSegment` (for run ids, steps and artifact
    names taken from a request, which then answer 404/400 instead of
    panicking), and `WorkRoot`, `CacheRoot`, `StepWorkspace` for the two
    local roots. `ProjectOf` exists and is tested; `/store` starts using it
    in S5a.
  - The agent builds keys from the task's `project_id` (already in the
    task) and refuses to start without a storage URL. `proto.Task.OutputDir`,
    `queue.RunInput.OutputDir` and `runWorkspaceDir` were unused by the agent
    and are removed.
  - `projectcleanup.cleanupTemplateSnapshots` is removed here: snapshots are
    under `objectkey.Project(p)`, which project delete already removes
    with `storage.DeletePrefix`. The rest of the project delete rewrite
    stays in S4d.
  - The orphan sweep excluded `work` and `cache` until S4d removed it.
  - `GET /system/settings` and `/system/storage/settings` report only the
    backend (`artifact_store.backend`, `effective.backend`); `status` and
    `reason` are gone with the store-less mode, and `StorageConfig.disabled`
    with the key.
  - There was no `make lint`; it is added (`go vet` +
    `scripts/check-objectkey.sh`) and the CI test job runs it. The script
    matches literals that start with `projects/` or `snapshots/` and the
    literal `"/runs/"`/`"runs/"`, so URL routes such as `"/projects/:id"`
    pass; one route path (`internal/membertunnel/remote.go`) is allowlisted.
  - The storage playbook keeps the "`file://` → `/store` rewrite in three
    places" rule: it is still true until S5a replaces it with the planner.
- **S4c Repositories and run calls (A7).** Files: `internal/notebook/volume.go`,
  `internal/viewer/*`, both store implementations, `internal/runlifecycle`,
  `internal/app/{serve,memberclient_local,member_project,artifacts}.go`,
  root `piper.go`. Check: **route boundary test**
  (`internal/app/project_boundary_contract_test.go`). It walks
  `gin.Engine.Routes()` for `/api/projects/:project_id/*` routes with a
  second path parameter. It seeds one of each resource in project A, maps
  each parameter name to A's id, and requests the route under project B,
  expecting 404. A route whose parameter has no seed fails the test, so
  new routes are covered automatically. The same test runs through a
  Home→Member relay. Plus a viewer `Open` with another project's run →
  404 (A9).

  Status: done. As built:
  - Project-scoped signatures: `VolumeRepository` (`Get`, `SetStatus`,
    `SetWorkDir`, `SetRuntimeID`, `Delete`), `viewer.Repository` (`Get`,
    `UpdateStatus`, `Delete`), `viewer.Manager.Stop(ctx, projectID, id)`,
    `runlifecycle` and App/root `CancelRun`, `RerunRun`, `RetryStep`,
    `BackfillSchedule`, `DeleteRun(s)WithArtifacts`, and the artifact
    `List(ctx, projectID, runID)`. `ServeDownload(w, r, projectID, …)`
    takes the context from the request. The handlers' own
    `vol.ProjectID != projectID` comparisons are removed. `ExistingIDs`
    is deleted.
  - One `viewer.Manager` is owned by the App (`App.viewers`, built in
    `New`); the `viewerMgr` router parameters are removed. `Open` checks
    `runs.Get(ctx, projectID, runID)` and answers `ErrRunNotFound` (404)
    before creating a row.
  - A7: `localMemberClient.ServeArtifact` calls `requireRun`; the Member
    artifact route calls the same method.
  - The run log stream answers 404 for an unknown run before it starts
    streaming (the boundary walk found it streaming for any id).
  - The boundary test runs as an admin, so the role layer never answers 403
    and every route must answer 404. Routes that validate the body or query
    before the lookup get valid input (`boundaryRequests`); no route is
    exempt. The two sub-collections that answered an empty list for an
    unknown parent (`runs/:id/mlflow-links`,
    `notebooks/:name/kernel-sessions` GET) now look the parent up in the
    request's project first and answer 404. At least 50 routes must be
    checked. The relay variant runs the Home with a
    `NewLocalMemberClient(member)` as both member and project member.
- **S4d R4 removals and A6.** Files: `internal/app/{artifacts,piper}.go`,
  `internal/template/handler.go`, `internal/serving/manager.go`,
  `internal/notebook/manager.go`, notebook repos, `internal/projectcleanup`,
  migration `00056` (A10). Checks: the rewritten Stop tests; a notebook A6 test;
  project delete stops viewers and removes their rows (A10);
  a submit failure leaves no row; project delete empties rows and the
  prefix (repotest + app test with `MemStore`).

  Status: done. As built:
  - The orphan sweep (`cleanupOrphanArtifacts`, the `orphan_artifacts`
    retention job, `runExistenceChecker`) and its `OutputDir` exclusion
    list are removed.
  - Template submit allocates the version, then writes the snapshot, then
    the row; it has no delete-on-failure blocks. An explicit version that
    exists is checked before the snapshot (`Repository.VersionExists`, new)
    and answers 409. A failure after the snapshot leaves unreferenced
    objects under `projects/<p>/snapshots/<id>/` until project delete;
    this is a recorded limitation. The snapshot id stays a separate uuid.
  - Serving and notebook Stop call the driver first and write status only
    after it succeeds; the restore code is gone. `serving.StatusStopping`
    is removed (Go, `openapi.yaml`, generated frontend types). Notebook
    Stop writes `stopping` through the new `Repository.MarkStopping`, which
    matches only `provisioning`/`starting`/`running`, so `failed` keeps its
    reason (A6).
  - Project delete: `CleanupLiveResources` cancels non-terminal runs
    (cancel only), stops notebooks, services and viewers
    (`viewer.Manager.StopProject`); then stats purge; then
    `RemoveStorage` (`DeletePrefix(objectkey.Project(p))` and the
    project's directories under the work and cache roots), whose error
    aborts the delete; then the row delete cascades. Migration `00056`
    adds the `viewers.project_id` FK with `ON DELETE CASCADE` (sqlite by
    table rebuild).
  - Failed run object/workspace deletes are left for project delete; this
    is a recorded limitation.
- **S4e Remote lifecycle.** Files: `internal/memberclient`,
  `internal/membertunnel`, `internal/app/serve.go` (`BeforeDelete`),
  `internal/federation`, `internal/project/repository.go`, `cmd/piper/{config,commands}`,
  root `piper.go`. Can run alongside S4c and S4d, because it touches no
  shared files except `serve.go`'s `BeforeDelete`; land it after S4d.
  Check: `membertunnel_e2e_test.go` deletes a project owned by the remote
  Member, and the Member's rows are gone; a config test that
  `home.projects` is an unknown key.

  Status: done. As built:
  - The owner's project delete is one function, `App.DeleteProject`
    (`internal/execplane/project_cleanup.go`): `CleanupLiveResources`, stats
    purge, `RemoveStorage`, then its own `projects` row. The local Member
    client calls it; the tunnel dispatch reaches it through the Member's
    local client. `App.RemoveProjectStorage` is removed;
    `CleanupProjectLiveResources` stays as the existing operator entry.
  - The Home's `BeforeDelete` is only `member.DeleteProject` for the owner.
    Any error from it (an unreachable Member included) answers 503, as the
    project handler already did for hook errors, and the Home keeps its
    row. A `member-local` project's row is deleted by the owner in the
    shared database; the handler's delete after it is a no-op.
  - The Member does not check the signed role for `DeleteProject`; like the
    other typed RPCs it relies on the Home's check (system admin on
    `DELETE /projects/:id`).
  - `federation.Service` no longer holds a `project.Repository`
    (`NewService(repo)`); `federation.ErrProjectNotFound` and the
    `project.owner_set` audit event type are removed with
    `SetProjectOwner`. Home mode's owner resolver uses only the request's
    `owner_member_id` (default `member-local`). The frontend had no
    owner-change UI and openapi no owner-change endpoint.
  - `home.projects` is rejected as an unknown key by the strict loader
    (`TestLoaderRejectsHomeProjects`).
  - Limitations: a failure after the owner deleted its row but before the
    Home deletes its directory row leaves the Home's row; repeating the
    delete calls `DeleteProject` again, which finds nothing and succeeds.
    G4 (the Member workload listener) stayed open for step 5 and closed
    in S5c.

**Step 5**
- **S5a Planner, token, `/store`.** Files: new `internal/access`,
  `internal/app/{serve,piper,runtime_composition,agent_exec}.go`,
  `internal/pipelinedispatch`, `internal/directruntime`,
  `internal/k8sruntime/pipeline`, `internal/pipeline/pipelinedriver/*`,
  `internal/pipeline/worker/agent`, `internal/queue`, `internal/proto`,
  `cmd/piper/config` (keys, `workload_url` merge), `internal/manifest/driver.go`
  (`pod_template` rule: `piper-*` Secret refs and `hostPath`), the baremetal
  log line. Checks:
  - `/store` with A's token on `projects/B/…` GET, PUT and list → 403, and
    with no token → 401, for the built-in store, `MemStore` and an s3 fake.
  - Docker e2e: no token or storage URL in the container's argv or env
    (inspect). Flip `pipelinedriver/k8s/driver_test.go:57-78` to assert
    the absence.
  - Lint: no `"/store"` literal outside `internal/access`.
  - A manifest test that rejects `pod_template` `piper-*` Secret refs and
    `hostPath`.
  - A token of a deleted and re-created project with the same id → 401.

  Status: done. As built:
  - `internal/access.Planner` (`New`, `Step`, `Token`, `Authorize`,
    `RegisterStore`) owns the per-runtime plan. Baremetal gets the store
    URL and token and the server's work root for both dirs; docker and k8s
    get `runtime.workload_url + "/store"`, the project token and
    `/piper-inputs`/`/piper-outputs`. The access travels only in the task
    file (`proto.Task.Access`); argv carries `--task-file`,
    `--result-file`, `--input-dir` and `--output-dir`. `taskStorageFor*`,
    `queue.SetStorageConfig`, `Task/ExecSpec.StorageURL/StorageToken`, the
    agent's `--storage-url`/`--storage-token` and `workloadTokenMiddleware`
    are deleted.
  - The token MAC is unpadded base64url. `/store` is registered for docker
    and k8s on every backend (PUT, GET and `list=1`; no DELETE) and checks
    both `objectkey.ProjectOf(key)` and the `objectkey.Project(pid)`
    prefix, so `projects/proj` does not match `projects/proj-a/…`.
  - `server.workload_key` and `server.metrics_token` are always generated
    (trusted and member mode too); `app.Config.Validate` requires
    `runtime.workload_url` and `server.workload_key` for docker and k8s.
    `/metrics` compares the metrics token in constant time.
  - `pod_template` is checked by `manifest.DriverK8sSpec.Validate`, called
    from pipeline step resolution and notebook validation.
  - Departures: `S3Store.Put` spools a non-seekable body to a temp file,
    because the AWS SDK refuses an unseekable stream over plain HTTP and
    `/store` PUTs arrive as request bodies. `k8slauncher.CreateJob` takes
    `StepDirs`, and docker and k8s drivers reject non-absolute dirs. The
    baremetal `.results` dir moved under the work root. Serving access was
    left to S5b, which replaced it at its owner (`Planner.Model`).
  - Limitations: trusted mode with no authenticator still serves the
    Home's `/metrics` without a token.
- **S5b Serving access.** Files: `internal/serving/dispatch/localdriver{,/k8s}`,
  `cmd/piper/commands/internal_artifact_download.go`, `internal/artifact`
  (local path → `Planner.Model`). Checks: k8s serving with an s3 backend
  fetches through `/store` (fake clientset asserts the Secret is a volume
  on the init container only); docker mount source is under the store
  root or the cache root.

  Status: done. As built:
  - `Planner.Model(ctx, p, artifact.Model)` returns `serving.ModelPlan`
    (`HostDir` or `Fetch{Access, Key}`). The types live in `internal/serving`,
    the driver contract, because `internal/access` imports
    `internal/artifact`, which imports `internal/serving`;
    `serving.ResolvedModel` is `{RunID, ModelPlan}`. `access.Config` gains
    `CacheRoot`; the store and the cache root are required for baremetal
    and docker. A remote store's folder is staged into a temporary sibling
    (mode 0755) and renamed into place, so a failed download leaves no
    partial folder. `Resolver.LocalPath`, its `outputDir` and
    `serving.ModelTarget` (`Driver.ModelTarget`, `Manager.ModelTarget`)
    are removed: the planner decides per runtime.
  - k8s serving: the Secret `piper-svc-<16 hex of sha256(p, name)>-access`
    holds only `access.json` (a JSON `proto.Access`: `<workload_url>/store`
    and the project token), mounted 0444 at `/piper-access` into the
    `artifact-download` init container alone. The init container's argv is
    `internal artifact-download --access-file /piper-access/access.json
    --prefix <key> --destination /piper-artifact`; the key is not secret.
    `WithStorage`, the `PIPER_STORAGE_*`/`PIPER_ARTIFACT_*` env and the
    command's `--storage-url`/`--storage-token` flags and env fallbacks are
    removed. Services deployed before this keep their old `-artifact`
    Secret until Stop (no migration, ADR 0008); Stop deletes only the new
    name.
  - Checks: `TestServingK8sDirectRuntimeLifecycle` (built-in and s3
    store), `TestDeployFetchesThroughStoreWithAccessSecretOnInitOnly`,
    `TestModelPlanPerRuntime` (store root and cache root),
    `TestE2E_DockerServingFromUpload` inspects the mount source.
- **S5c Member workload listener.** Files: `cmd/piper/commands/server.go`
  (`runMemberMode`), `internal/app/serve.go` (`registerWorkloadRoutes`).
  Check: Home+docker-Member e2e (§8 topology), including the `/store` 403.

  Status: done. As built (superseded in part by S6a of
  [control-execution-split](control-execution-split.md#implementation-slicing)):
  - `App.WorkloadHandler` mounts `/store` (docker, k8s), `/health` and
    `/metrics`; `App.ServeWorkload` (`Piper.ServeWorkload`) serves it on
    `runtime.workload_addr` with `server.tls` (the TLS and shutdown code is
    shared with `Serve` as `listenAndServe`), in the Home process and on a
    Member alike. A Member rejects `server.http_addr`. `/metrics` takes only
    `server.metrics_token` on both listeners, because a Member runs in
    trusted mode with no users and would otherwise serve it open. `runMemberMode` runs the tunnel client and the listener
    together; either stopping stops the other.
  - `NewPiper` runs `EnsureServerSecrets` in every mode, so a Member
    generates its own `workload_key` and `metrics_token`.
  - Check: `TestE2E_HomeWithDockerMemberWorkloadListener` (tag e2e, needs
    `PIPER_PIPELINE_DOCKER_E2E_IMAGE`; `PIPER_GOLDEN_DOCKER_HOST` on a
    Linux daemon): a two-step run of a Member-owned project submitted
    through the Home passes an artifact through the Member's `/store`;
    the Member's `/store` answers 401 without a token and 403 with another
    project's token, `/metrics` 401 with a project token.

**Step 8**
- **S7a A3 pin.** Status: done. Files: `internal/execplane/service_api.go`,
  `internal/execplane/execplane.go`, `internal/runlifecycle/recovery.go`,
  `internal/runlifecycle/manager.go`, `internal/serving/manager.go`. Check:
  pinned-run e2e (deploy → new successful run → Restart → same `run_id`);
  `on_success.deploy` keeps the stored YAML byte-identical. A5 landed in
  S3a and A6 in S4d.
  As built:
  - `App.deployService(ctx, projectID, yaml, pinnedRunID)` is the one
    deploy path; `DeployService` (the `POST /services` hook and
    `Piper.DeployService`) passes `""`. A pin replaces only the
    `from_artifact.run` handed to the resolver; the YAML is stored as
    given and the resolved run goes to `services.run_id`.
  - `runlifecycle.Deps.DeployService` takes the run id and is wired to
    `deployService`, so `on_success.deploy` passes the stored YAML bytes
    and the finished run; the `yaml.Marshal` round trip is gone.
  - A pin on a `from_upload` service is an error
    (`service … serves upload …; it cannot be pinned to run …`). Restart
    never hits it (an upload service has no `run_id`); an
    `on_success.deploy` naming an upload service logs it as a failed
    auto-deploy, where it used to restart the service on the same upload.
  - Restart with a pinned run whose row or artifact is gone answers 400
    with the resolver's `model … of run <id> not found`; it does not fall
    back to `latest`.
  - k8s Pod recreation needed no change: the key is in the Deployment's
    init-container args (`--prefix`) and the access Secret holds only the
    store URL and token, so a recreated Pod fetches the same run's folder.
  - Tests: `TestServiceRestartKeepsDeployedRun` (Restart keeps the run,
    redeploy re-resolves `latest`), `TestServiceRestartPinnedRunGoneIsNotFound`,
    `TestOnSuccessDeployPinsFinishedRunAndKeepsYAML` (`internal/execplane`),
    and `TestE2E_OnSuccessDeployTriggersRedeploy` (tag e2e, baremetal)
    extended with the byte-identical YAML, Restart after a newer run, and
    redeploy checks.
  - `pipeline.DeployTrigger.Artifact` is parsed but unused; the service's
    own `from_artifact` step and artifact are what get pinned.

## Decisions

Taken in coordinator review, 2026-12-05, and folded into the sections above.

1. `storage.disabled` is removed. Startup fails when the store cannot be
   opened, and the store-less read paths are deleted (§4, S4b).
2. An upload is a named, write-once folder (user decision, 2026-12-05):
   one request creates it, an existing name answers 409, nothing changes
   it afterwards. `from_upload` names it, so a service serves the same
   bytes after Restart and Pod recreation. If a referenced upload is deleted,
   Restart fails with a named not-found error (§2.1, §7, S3a).
3. Runs keep their YAML. Rerun or recovery of a run whose template version
   is gone fails with a named error. A schedule references its version
   through a foreign key, which blocks deleting that version: 409 naming
   the schedule (§2.2, S3b).
4. The project token is
   `HMAC(server.workload_key, project_id ‖ projects.created_at)`, using the
   row of the installation that issues and verifies the token. A
   re-created project rejects old tokens (§6, S5a).
5. `DriverK8sSpec.Validate` rejects `hostPath` volumes and `piper-*` Secret
   references. ServiceAccounts stay with cluster RBAC (§6, S5a).
