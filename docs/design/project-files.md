# Project files: browse what is stored, and delete it

> Status: Implemented

## Problem

A project's stored files can be neither seen together nor cleaned up.

- Run artifacts show only on the page of the run that made them, and the
  sources copied with a template version show nowhere. Nobody can tell what a
  project keeps or what takes the space.
- Run artifacts cannot be deleted by anyone. Runs have no delete route
  ([ADR 0002](../decisions/0002-no-general-soft-delete.md)), and retention
  (`server.retention.run_ttl`, `artifact_ttl`) is off by default and needs the
  config file and a restart. A schedule's `max_runs` covers only its own runs.
- Objects left by a failed template submit or upload stay until project delete.
- Retention does not look at what is in use. `CleanupRetention` and
  `CleanupScheduleRetention` delete a run's objects even when a service was
  deployed from that run. With the built-in store on baremetal and docker the
  service reads that very folder (`access.HostModels`); on k8s the next pod
  cannot fetch it.

GitLab has an Artifacts page per project that also deletes, plus expiry. GitHub
Actions deletes artifacts by hand from the run, plus expiry.

## Non-goals

- No rename, move, edit or overwrite. A run, a service and a template version
  name the files they use; a file that can change under them breaks what they say.
  A new file comes in as an upload, as today.
- No run delete. The run and its metrics stay under ADR 0002; its steps' logs are
  among its files ([workload-logs](workload-logs.md)) and go with them.
- No table of files. The store is the only record.
- No retention settings in the UI, and no sort by size across folders.
- Notebook volumes are not in the store; JupyterLab browses them.

## Design

**Page.** Data → Files, for project admins: a folder browser over the project's
prefix, one level at a time, with a breadcrumb. A row's name is the folder's or file's
own name, in name order.

| Folder | Holds | Belongs To |
|---|---|---|
| `runs/` | `<run>/<step>/<artifact>/…` | the pipeline's name |
| `uploads/` | `<id>/…` | the upload's name |
| `snapshots/` | `<id>/…` | template name and version |

The first level under each is an id, so a Belongs To column gives the name the
server knows, or "Not in use" for a folder with no row. Rows show size and time; a folder's size is
the sum of what is in it, read for the folders on the page. A file has preview and
download. Rows can be selected and deleted together, after a confirm that names
them and says it cannot be undone.

**API**, admin, relayed to the owning Member like every project route:

- `GET /files?prefix=&limit=&offset=`: one level (`storage.Store.List` with `/`).
- `GET /files/{path}`: one file, as an attachment.
- `DELETE /files/{path}`: a file, or a folder and everything in it.

`path` is relative to the project; `objectkey` builds the key and refuses `..`.

**Who deletes.** The route deletes nothing itself. It hands the path to the
component that owns that prefix, which answers 409 with the reason when the file
is in use:

| Prefix | Owner | Refuses |
|---|---|---|
| `runs/<run>/…`, down to one file | `runlifecycle.Manager` | the run has not ended, or is the `run_id` of a service (running or stopped: Restart deploys it again) |
| `uploads/<id>` | `internal/upload` | a part of an upload; a service's stored YAML names it |
| `snapshots/<id>` | `internal/template` | a template version has it; delete the version instead |

A folder whose row is gone has no user, so its owner deletes it. Retention calls the
same lifecycle method, so `artifact_ttl`, `run_ttl` and `max_runs` keep a run in use.

**Cache.** With a remote store, baremetal and docker services read a copy under
`OutputDir/cache/` that nothing removes before project delete. Deleting a run's or an
upload's objects removes the copy with them.

**Deploy.** Each artifact of a successful run gets Deploy on the run page, which opens
the deploy form with pipeline, run, step, artifact and the task's image filled in.

## Tree nodes changed

- [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle): deletes a
  run's files on request; keeps a run a service uses.
- [pipelines-templates](../architecture/components.md#pipelines-templates) and uploads:
  delete a folder no row names.
- [retention-deletion](../architecture/components.md#retention-deletion): its run jobs
  skip runs in use.
- [storage](../architecture/components.md#storage): the listing and download routes.
- [ui](../architecture/components.md#ui): the Files page; the deploy form takes its
  model source from the address.
- Playbooks: [deletion](../playbooks/backend/deletion.md),
  [storage](../playbooks/backend/storage.md).

## State: new or changed owners

None. Each prefix keeps its one owner; `services` is read through
`serving.Repository`.

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest): the three routes above,
`x-piper-role: admin`; 404 for a missing path, 409 in use.

## Interactions with existing features

- Project scoping: every key is under `objectkey.Project(p)`.
- Deletion / cascade: project delete is unchanged.
- Status machines: none touched.
- Runtimes: the same on all three.
- Retention: keeps runs in use, above.
- Auth / roles: admin only; members and viewers still see artifacts on a run's page.
- Storage backend: `List` and `DeletePrefix`, which every backend supports.
- Remote Member: relayed like the others.

## Conflicts with principles and ADRs

None. ADR 0002 rejects soft delete and drops delete paths nobody needs; this is a hard
delete that is needed.

## Known limits

- A deploy that starts while the same files are being deleted can fail; deploying
  again resolves anew.
- After the latest successful run loses its artifact, a `latest` deploy answers "not
  found" until the next success. A retry that needs a deleted input fails naming it.
- A level is listed whole before it is paged, so a very large one opens slowly.

## Alternatives

- **A list of artifacts by run instead of a browser.** It shows neither snapshots nor
  leftovers, and frees only whole runs.
- **A tree beside or instead of the list.** Google Cloud Storage has both; S3's console
  and JupyterLab show one level at a time. Here one branch holds every run by id, which
  a tree would unfold into hundreds of nodes, and size, time and selection need a list.
- **Delete raw keys directly in the store.** Simplest, and it breaks running services
  and leaves upload and template rows that point at nothing.
- **Only retention.** It cannot free space now, and one age does not suit every
  pipeline.

## Test plan

- Each owner: refuses what is in use, deletes the rest and the leftovers. The four ways
  a run's objects go all keep a run a service uses, running and stopped.
- Route contract test: role, project scoping, `..`, 404, 409.
- Playwright: an admin opens folders, previews, deletes several; a member has no page.
- Golden e2e on each runtime: deploy, delete the run's files → 409, the service still
  answers.

## Rollout notes

No migration and no config change. `DELETE /uploads/{name}` now answers 409 while a
service uses the upload; it used to delete the files under the running service. With retention on, runs in use are kept longer than
their TTL.
