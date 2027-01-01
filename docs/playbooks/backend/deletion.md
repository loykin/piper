# Deletion and Retention

> Read this when: adding a delete path, a `deleted_at` column, an FK, or a retention job.
> Parent: [components.md#retention-deletion](../../architecture/components.md#retention-deletion)

Piper does not use `deleted_at` soft-delete as a general pattern, and new
work should not introduce one
([ADR 0002](../../decisions/0002-no-general-soft-delete.md)). The schema has exactly one `deleted_at`
column (`mlflow_integrations`), and it exists for a narrow, local reason:
`mlflow_experiment_links`/`mlflow_run_links` reference the integration row
through a composite FK, and hard-deleting it would CASCADE-wipe their
mapping history — the column is an FK-anchor-preservation trick, not
evidence of a repo-wide "keep everything for undo/audit" philosophy. Do not
reach for it just because a resource "feels like" it should be recoverable.

When a resource's data must survive the deletion of something else it
normally belongs to, the established fix is to **drop the FK and treat the
parent id as a plain tag**, not add a `deleted_at` flag:
`notebook_history`/`service_history` in the execution baseline
(`internal/store/migrations/execution/*/00001_baseline.sql`) do exactly
this — they have no FK to
`projects(id)` at all, and the retention jobs for records (`execstore.Records`) are their only
lifecycle policy, independent of whether the project they reference still
exists.

When a resource has no independent reason to survive at all, prefer
removing the ability to delete it manually over adding a soft-delete escape
hatch. Runs, notebook history and serving history have no manual delete
route; their lifecycle is governed solely by automatic retention. A run's
stored files do: see [Stored files](#stored-files). Before adding
`deleted_at` to a table, check whether the actual requirement is "another
table's FK needs this row to keep existing" (soft-delete fits) or "this data
should outlive a different parent resource" (drop that FK instead) or
"nothing needs this to be deletable by a user at all" (remove the delete
path, lean on retention).

## Stored files

`DELETE /projects/{p}/files/{path}` (project admins, `internal/execplane/files.go`)
deletes a file or a folder from the store, for good, as a file browser does. It
asks no owner and checks no use; do not add a rule for a folder there
([project-files](../../design/project-files.md)).

Deleting a resource is its owner's: `removeUpload` (`uploads.go`) answers 409 while
a service's YAML names the upload, and retention (the two periods of the project,
else `run_ttl` and `artifact_ttl` of the config, and `max_runs`) skips a run a service was deployed from or a
TensorBoard shows, one marked Keep, and the newest success of each pipeline, which
`run: latest` deploys (`held` in `internal/store/execstore/deletion.go`). Both ask the execution store who uses it
(`Repos.ServiceWithModel`, `Repos.MarkDue`). A new table that names a run says in
`runTables` (`internal/store/execstore/holds.go`) whether it holds the run, is a part of it, or is
history; a test fails until it does.

A run is deleted by its mark, `runs.deletion` (`run.Deletion*`): one statement marks what is due and
not held, then its files go, and its row last, with its metrics in the same database, so that a pass that fails is
continued by the next. Whoever writes a row that needs the files of a run calls `runsql.Use` in the
same transaction; it answers `run.ErrDeleted`, a 409, when the run is marked.

Nothing deletes an unbounded number of rows in one statement: a SQLite file has one connection, and a
run with a million metrics stopped every other request for 7 seconds. `DeleteRun` and `DeleteProject`
(`internal/store/execstore/deletion.go`) delete metrics in batches, before the row.

Metrics in a store of their own (`stats.metrics.url`) are not deleted: Piper only writes and reads
there, and the policy of the store drops old ones. So no delete waits for that store.

Whatever is deleted, its files go through `internal/projectfiles`, the one place that knows
where they are: the store, the copies for services, the work folders and the prepared
directories (`scripts/check-delete.sh`).

## Project delete

Deleting a project is deleting its rows plus its `projects/<p>/` prefix;
there is no separate orphan cleanup. One rule: **the installation that owns
the project deletes everything it owns, including its own `projects` row
(execution plane); the Home deletes its `project_directory` entry (control
plane).** The two are different tables in different databases, each with
one writer; no FK crosses them
([ADR 0010](../../decisions/0010-separate-control-and-execution-planes.md)).
Create runs the other way round: the Home's `BeforeCreate` hook calls
`member.CreateProject` on the owner, and only then writes the directory
entry, so the directory never lists a project its owner does not know.

The Home's project-delete hook (`WithBeforeDelete` in
`internal/controlplane/router.go`) only calls
`member.DeleteProject(ctx, adminAuth, ref)` for the project's owner
([contract-member-rpc](../../architecture/components.md#contract-member-rpc)).
For a remote owner the call goes over the tunnel
(`membertunnel.MethodDeleteProject`); for `member-local` it goes over the
in-process Member transport, signed and verified the same way.
If the call fails, including an unreachable Member, the handler answers 503
and the Home keeps its directory entry, so the delete can be retried. Then
the handler deletes the Home's directory entry.

On the owner, `App.DeleteProject` (`internal/execplane/project_cleanup.go`) is the
one implementation, called by the local Member client and, through it, by
the tunnel dispatch. It runs, in order, and any error aborts the delete:

1. `projectcleanup.CleanupLiveResources`: cancel the project's non-terminal
   runs (cancel only, no row deletes), and stop its notebooks, services and TensorBoards.
2. `projectfiles.Files.DeleteProject`:
   `storage.DeletePrefix(objectkey.Project(p))`, then remove the
   `objectkey.Project(p)` directories under the local work, cache and prepared
   roots (`objectkey.WorkRoot`, `CacheRoot`, `PreparedRoot`).
3. `execstore.Repos.DeleteProject`: the metrics, then the owner's `projects` row; every project-owned execution table
   goes with it through `ON DELETE CASCADE`. The
   history tables keep no FK and follow retention (above).

A project's owner is fixed when it is created (`POST /projects`
`owner_member_id`, default `member-local`); there is no owner change. Moving
a project is delete plus create, with an explicit copy of what should move
([ADR 0007](../../decisions/0007-projects-isolate-workload-data.md)).

Recorded limitations, with no sweep to cover them:

- Template submit writes the snapshot before the row. A submit that fails
  after the snapshot leaves unreferenced objects under
  `projects/<p>/snapshots/<template>/<version id>/`. It can be deleted in Files,
  or goes with the project.
- A project create whose directory write fails after the owner has created
  its `projects` row leaves an empty row on the owner. A repeated create
  with the same id adopts it (`CreateProject` is idempotent and keeps
  `created_at`); a create with a different id never sees it.
