# Project files: a file browser over the store

> Status: Implemented

## Problem

A project's stored files could be neither seen together nor cleaned up. Run
artifacts showed only on the page of their run, the sources of a template version
nowhere, and nothing could be deleted by hand.

The first version answered this with a page that knew the project's folders: it
looked up which pipeline, upload or template version an id folder belonged to, and
each folder had its own rule for what may be deleted. Every kind of folder was a
special case in the listing, the delete and the page, and a new kind would have
been one more. A file browser needs none of that.

## Non-goals

- No knowledge of what a folder means: no names from the database, no rule per
  folder, no "in use" check.
- No rename and no move. No `Store` backend has them.
- No table of files. The store is the only record.
- Notebook volumes are not in the store; JupyterLab browses them.

## Design

**Page.** Data → Files, for project admins: the project's prefix in the store, one level
at a time, with a breadcrumb. The same for every store (`s3://`, `http://`, `file://`),
because it uses only the `storage.Store` interface. A row is the name in the store,
folders first and then by name, and a file's size and time. A folder has neither, as in
any object store: adding them up reads every file below it, so opening the project would
read all of it. A file has preview and download. Upload puts the chosen files into the
open folder. The search box asks the store for the names in the open folder that begin
with the text, so it finds them on any page. Rows can be selected and deleted together,
after a confirm that names them and says it cannot be undone.

**API**, admin, relayed to the owning Member like every project route:

- `GET /files?prefix=&limit=&offset=`: one level (`storage.Store.List` with `/`) of what
  begins with `prefix`: `runs/` is a folder, `runs/iris` what in it begins with `iris`.
  A folder with nothing in it is an empty list: a store has no folders of its own.
- `GET /files/{path}`: one file, as an attachment.
- `PUT /files/{path}`: the body becomes the file, replacing one of that name.
- `DELETE /files/{path}`: a file, or a folder and everything in it.

`path` is relative to the project; `objectkey` builds the key and refuses `..`.

**Folder names say what they are.** The page cannot, and need not, look anything up:

```text
runs/<pipeline>/<pipeline>-<yyyymmdd>-<hhmmss>-<8 hex>/<step>/<artifact>/…
snapshots/<template>/<template>-<yyyymmdd>-<hhmmss>-<8 hex>-v<version>/…
uploads/<name>/…
```

The id is the rule (`internal/nameid`), and it is the id everywhere: row, key, API and
log. A sweep's or backfill's run has a part after it. The folder of a run is read out of
its id by `objectkey`, so no path builder has to carry the pipeline's name. One folder a
pipeline keeps `runs/` as short as the list of pipelines, and frees all of one
pipeline's files with one delete. A name keeps its letters and digits, of any script, in
lower case; what is between them becomes `-`, so `Iris v2` and `iris-v2` share a folder,
and their runs stay apart in it.

**Uploads have no table.** One repeated what the store already knows (name, size, count,
time), so a file deleted here left a model that was not there. The folder is now the
model. Runs and template versions keep their rows: status, parameters, metrics and
versions are not files.

**What stays with its owner.** Deleting a model on the Models page still refuses one a
service uses, and retention still skips a run a service was deployed from. Those delete
a resource; Files deletes files.

**Deploy.** Each artifact of a successful run gets Deploy on the run page, which opens
the deploy form with pipeline, run, step, artifact and the task's image filled in.

## Tree nodes changed

- [storage](../architecture/components.md#storage): the four routes.
- [ui](../architecture/components.md#ui): the Files page; the deploy form takes its
  model source from the address.
- Playbooks: [deletion](../playbooks/backend/deletion.md),
  [storage](../playbooks/backend/storage.md).

## State: new or changed owners

`uploads` (table) is gone. The page writes what an admin tells it to, as any client of
the store could.

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest): the four routes above,
`x-piper-role: admin`.

## Interactions with existing features

- Project scoping: every key is under `objectkey.Project(p)`.
- Deletion / cascade: project delete is unchanged.
- Status machines: none touched.
- Runtimes: the same on all three.
- Retention: unchanged.
- Auth / roles: admin only; members and viewers still see artifacts on a run's page.
- Storage backend: `List`, `Get`, `Put` and `Delete`, which every backend supports.
- Remote Member: relayed like the others.

## Conflicts with principles and ADRs

None. ADR 0002 rejects soft delete and drops delete paths nobody needs; this is a hard
delete that is needed.

## Known limits

- What uses a deleted file no longer finds it: a service fails when it next starts, a
  template version stays in its list without its files, a retry that needs
  the file fails naming it.
- A service gets a replaced model when it is deployed or restarted, not while it runs. On
  baremetal and docker it reads the store's folder itself (`file://`), or a copy under
  `OutputDir/cache/` that each start fetches whole; services of one model share it, so a
  running one that reads its files again sees the new ones.
- Two uploads of one new model name at the same moment write one folder. If one of them
  fails, it takes the folder with it, the other's files included. Upload it again.
- S3 can hold a file `a` and a folder `a/` side by side. A delete of either deletes both.
- Search matches the beginning of a name, as the store does, and minds case.
- **Cost.** A page reads one level, whatever is below it, and lists it whole before it is
  paged: S3 answers 1,000 names a request, so 10,000 runs of one pipeline are 10 requests
  in a row. The Models page reads the names of all uploaded files, at the same rate.
- **Deleting a folder deletes its files.** S3 has no folder to delete: it takes 1,000
  files a request. An `http://` store takes one request a file, so a large folder there
  is slow. A delete that is cut off leaves the rest; the same delete again finishes it.

## Alternatives

- **Names and rules per folder** (the first version): special cases in three places for
  what the paths already say.
- **A list of artifacts by run instead of a browser.** It shows neither snapshots nor
  leftovers, and frees only whole runs.
- **A tree beside or instead of the list.** Google Cloud Storage has both; S3's console
  and JupyterLab show one level at a time. Here one branch holds every run by id, which
  a tree would unfold into hundreds of nodes, and size, time and selection need a list.
- **Only retention.** It cannot free space now, and one age does not suit every
  pipeline.

## Test plan

- Store test: a prefix that ends inside a name, on every store.
- Route test: list, search, page, upload, replace, download, delete a file and a folder; `..`
  and an empty path are refused; another project's files are untouched.
- Playwright: an admin opens folders, uploads, previews, deletes several; a member has
  no page.
- Golden e2e on each runtime: upload, read and delete through the API.
