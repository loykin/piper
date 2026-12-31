# Deleting old data

> Status: Implemented. How it works now is in [retention-deletion](../architecture/components.md#retention-deletion).

## Problem

Piper can delete old runs, but nobody finds out, and what it deletes is not complete.

**It is off and hidden.** `server.retention.run_ttl`, `artifact_ttl`, `notebook_history_ttl`
and `service_history_ttl` are all 0 by default, no guide names them, and no page shows them.
They count for the whole installation, so a project for trials and one for a product keep
their data equally long. Only a schedule's `max_runs` can be set in the UI.

**It leaves things behind.** Measured on a copy of the demo (60 runs, 58 older than the limit):

| Setting | Deleted | Left |
|---|---|---|
| `run_ttl` | 58 runs, their files (30 MB) and work folders (61 MB) | all 534 metrics of those runs, which no page or API can show any more |
| `artifact_ttl` | the files (30 MB) | the work folders (61 MB), twice as much, holding copies of the same files |

**It does not say so.** A run whose files were deleted lists no artifacts, as if it had made
none. Retry is still offered, and would continue from outputs that are gone.

**It repeats and can lose track.** The jobs run every 15 seconds. `artifact_ttl` has no record
of what it did, so it lists and deletes the files of every old run again each time. All old runs
are read at once, with their YAML. A run's row is deleted before its files, so when deleting
the files fails they stay until somebody finds them or the project goes.

**Nothing protects a run that matters**, except a service or TensorBoard that uses it. The best
run of an experiment goes with the rest.

**Deleting rows does not free the disk with SQLite.** The file keeps its size: the freed pages are used
for new rows but never returned. Piper opens its files with `auto_vacuum` off and never runs `VACUUM`.

**Nobody can see the settings.** Backends in the system menu shows a Member's store and metric backend, but
not its database, its size or how long it keeps data.

**Some records have no limit at all**:

| Data | Today |
|---|---|
| Metrics | `stats.metrics.retention`, off by default |
| Agents' run requests, notebook executions | never |
| Delivered MLflow events, links of runs to MLflow | never |
| Sign-in history, federation audit events | never |
| Sessions, idempotency records, prepared folders | deleted already |

## Non-goals

- Deleting what a person made: templates, uploads, notebooks and their volumes, credentials,
  schedules, the page of an experiment. These have their own Delete.
- A Delete button for a run ([ADR 0002](../decisions/0002-no-general-soft-delete.md)). A run's
  files can be deleted in Files.
- A trash, or undo. The preview and Keep come before the delete.
- Limits by size. The store keeps no sum, and adding it up reads every file.
- An archive to another store before deleting.
- Finished Kubernetes Jobs, images and logs outside Piper. `ttl_after_finished` and the runtime do that.

## Design

### How others do it

| Product | What it does | What we take |
|---|---|---|
| [Harbor](https://goharbor.io/docs/edge/administration/garbage-collection/) | A project's rules choose what goes, with a dry run; a separate job of the administrator frees the space | Choosing, deleting and freeing space are three parts. The preview |
| [Argo Workflows](https://argo-workflows.readthedocs.io/en/latest/walk-through/artifacts/) | A finalizer keeps the workflow until its artifacts are deleted; a failure is shown on it. The [archive](https://argo-workflows.readthedocs.io/en/latest/workflow-archive/) of statuses has its own period | The row goes last and records what is left. Files and records have separate periods |
| [GitLab](https://docs.gitlab.com/ci/jobs/job_artifacts/) | Artifacts expire, except those of the newest successful pipeline; a Keep button; a default of the instance | The newest successful run, Keep, the installation's default |
| [Weights & Biases](https://docs.wandb.ai/models/registry/link_version) | Linking an artifact to the registry ends its period, so that a model in use does not expire | A run in use is held |
| [MLflow](https://mlflow.org/docs/latest/api_reference/cli.html), [Airflow](https://airflow.apache.org/docs/apache-airflow/stable/howto/usage-cli.html) | A command, `mlflow gc` or `airflow db clean` | Not taken: somebody has to remember it |

### What is wrong with the structure

Adding the features to the code as it is would make these worse:

1. **Choosing and doing are one function.** `CleanupRetention` reads the periods, finds the runs, asks who
   uses them and deletes files and rows. A preview would have to repeat its rules.
2. **It is in the module that starts runs.** `runlifecycle.Manager` holds the periods, the
   repository of TensorBoards and two functions that delete folders, only for this.
3. **A run's files have no owner.** They are in three folders (store, cache, work), and three places know which:
   `deleteStored` and `deleteRunWorkspace` in `execplane`, and `RemoveStorage` in `projectcleanup`. That is how
   `artifact_ttl` came to forget the work folder.
4. **"In use" is answered from two lists read earlier**, so a service deployed in between is missed. Uploads have a second version of the same question.
5. **A job tells nobody what it did.** `retention.Job` returns nothing; a failure is a line in the log.
6. **Metrics are cleaned in the composition root** (`execplane.cleanupStats`), and the control plane has no jobs at all.
7. `run.Repository.Delete` and `StepRepository.DeleteByRun` have no caller; the deletes that run are elsewhere (`execstore`).

### Modules

```
             retention            when, how long, what happened
            /    |     \
     rundelete  records  prepared …     one Job each
      /   |   \
 run repo files metrics                 the owners of the data
```

| Module | Does | Must not |
|---|---|---|
| `internal/retention` | Runs the jobs hourly; keeps the last result | know a table, a folder or a rule about runs |
| `internal/rundelete` (new) | Deletes runs: takes what the run repository marked, then files, metrics, row. Preview. It is a `Job` | decide periods, or read services and TensorBoards |
| `run.Repository` | One condition for "due and not held", used by the count and by the mark; `keep`; the state of a deletion | touch files or metrics |
| `internal/projectfiles` (new) | The only place that knows the folders: `Delete(key)`, `DeleteRun(project, run)`, `DeleteProject(project)` over store, cache, work and prepared | know why something is deleted |
| `statsstore` | Deletes the metrics of runs, for each backend | know periods, except its own `metrics.retention` |
| `store` | `ReleaseSpace` for each database | know who deleted |

```go
// retention
type Job interface {
	Name() string
	Run(ctx context.Context, now time.Time) (Result, error) // Result: counts by kind
}

// rundelete, to what it needs
// after step 3; step 1 takes the lists of the run repository
type Runs interface {
	CountDue(ctx, project string, due run.Due) (run.DueCount, error)
	MarkDue(ctx, project string, due run.Due, limit int) (int, error)
	Deleting(ctx, project string, limit int) ([]run.Deleting, error)
	FilesDeleted(ctx, project, id string, at time.Time) error
	Delete(ctx, project, id string) error
}
type Files interface{ DeleteRun(ctx, project, id string) error }
type Metrics interface{ DeleteRuns(ctx, project string, ids []string) error }
```

What goes away: `runlifecycle/retention.go`, `runsInUse`, both `Delete…WithArtifacts`, and `RunTTL`, `ArtifactTTL`,
`RunDeleter`, `TensorBoardRepo`, `DeleteFiles` and `DeleteWorkspace` from its `Deps`; `deleteStored`,
`deleteRunWorkspace` and `cleanupStats` from `execplane`; its own check of who uses an upload; `RemoveStorage` from `projectcleanup`; the methods
without a caller. `runlifecycle` starts and continues runs and no longer ends their existence.

**A new kind of data joins in one place.** A kind of record brings a `Job` and is registered at composition. A new table that
names a run must say what it is, or a test fails: the test reads the tables with a `run_id` (or, for links to MLflow, a `source_id`)
from the schema and compares them with one list, "holds the run" (`services`, `tensorboards`), "goes with the run" (`steps`,
`run_metrics`, `mlflow_run_links`) or "history" (`service_history`). The holding condition is built from the
same list. An upload is held by the same answer (a service names its key), so its Delete asks there too. With such a list the metrics would not have been forgotten.

The control plane builds its own `retention` runner with its jobs. No module is shared between the planes but
that package, which knows neither.

### Two periods

A run is a small row and large files, and they lose their value at different times. The parameters
and metrics are what an experiment compares; the files matter until the model is chosen.

| Period | Deletes | Keeps |
|---|---|---|
| **Files** | the run's files and logs in the store, its work folder, its copy in the cache | the run, its steps, parameters and metrics |
| **Runs** | all of the above, the run, its steps, its metrics and its MLflow link | the experiment's page |

Both count in days from the end of the run. A run that has not ended is never deleted. When both
are set, Files may not be longer than Runs.

### Who sets them

The installation's config gives the defaults, as now, and 0 means never. A project admin can set
other periods for the project, "never" included. A project that sets nothing follows the config, also when
it changes later.

**Both stay off until somebody sets them.** An upgrade must not start deleting results.

### What is never deleted

- A run that a service was deployed from or a TensorBoard shows (as now).
- A run marked **Keep**. Any member can set and clear it, on the run and in the comparison of an
  experiment. Neither period nor `max_runs` deletes it.
- The newest successful run of each pipeline, with its files. A service with `run: latest`
  deploys from it, and a pipeline that runs twice a year would otherwise have no model to deploy.

`max_runs` of a schedule stays: it is a count, and deletes the whole run, with the same exceptions.
A kept run does not use up one of its places.

### How a run is deleted

A run gets a column `deletion`, which only moves forward:

| Value | Meaning | Next |
|---|---|---|
| empty | whole | a mark, when it is due and not held |
| `files` | its files are being deleted | `files_done` |
| `files_done` | only the run is left | `run`, when the run is due |
| `run` | everything is being deleted | the row is gone |

1. One statement marks the runs due with `files` or `run`, at most 200 of a project at a time. Its
   condition holds everything in "never deleted", so a run is checked and marked in one step.
2. The files, the work folder and the cache copy are deleted.
3. For `files` the state becomes `files_done`. For `run` the metrics go next and the row last.

The row is the record of what is left to do. When a step fails or the server stops, the next pass
finds the run in the same state and goes on; every step may be repeated. A run with
`files_done` is not looked at again until the run itself is due. This replaces the order
of today, where the row goes first, for `max_runs` too.

Deploying, starting a TensorBoard and Retry are refused with 409 for a run whose `deletion` is
not empty: "The files of this run were deleted on 3 March." Rerun still works, as it starts from the
beginning. The check is part of the statement that writes the service, the TensorBoard or the
reopened run (`ReopenFailed`), so a run cannot be marked in between.

The passes run once an hour, the first one minute after the start. A pass goes on until nothing
is due.

### Metrics go with their run

Today metrics have a life of their own on purpose, but every way to read them goes through the
run, so metrics without a run are of no use. Each backend of `statsstore` deletes by run, next to by project. `stats.metrics.retention` stays, for those who want
metrics to go earlier.

### Giving the space back

What a deleted row leaves is different for each database:

| Database | After a delete | What Piper does |
|---|---|---|
| SQLite | the file keeps its size | returns free pages after each pass |
| PostgreSQL | autovacuum makes the space usable for new rows; the file rarely shrinks | nothing. `VACUUM FULL` locks the tables and is the administrator's decision |
| ClickHouse, Elasticsearch, InfluxDB | merges and compaction free it later | nothing |

SQLite offers two ways. Measured with Piper's driver on a file of 589 MB with 80% of its rows deleted, on a local SSD:

| Way | Time | Longest wait of a request | Needs |
|---|---|---|---|
| `VACUUM` | 0.4 s for the 117 MB that were left | all of it, and it grows with the data left | free disk for a second copy |
| `incremental_vacuum`, 1000 pages (4 MB) at a time | 1.5 s in 121 parts | 21 ms | `auto_vacuum=INCREMENTAL` in the file |

Piper has one connection to a SQLite file, so everything waits while either runs. It uses the second: new files
are created with `auto_vacuum=INCREMENTAL`, and a pass that deleted something releases the free
pages part by part, then shortens the write-ahead log (`wal_checkpoint(TRUNCATE)`), which had grown to the size of
the file in this measurement.

An existing file changes its mode only through one `VACUUM`. The first start of the new version runs it
before it takes requests, and logs its start and end. If it fails, for example for want of disk, the server
starts all the same, the space is only reused as today, and the page below says so; the next start tries again.

**There is no setting for it.** The right way follows from the database, and there is nothing a user could choose
better: off would only keep the disk full. The step is one method of the store, `ReleaseSpace`, with an
implementation for SQLite and one for PostgreSQL that does nothing, so the retention job has no case for a
database. The same method serves `control.db`.

### Files: Piper's part and the store's

Stores have rules of their own, such as the lifecycle rules of S3. They could do two different jobs.

**Which run's files go, and when, is Piper's.** A lifecycle rule selects by prefix, tag, size and the age of
the object. It cannot know that a run is marked Keep, serves a model or is the newest successful one,
it cannot tell Piper what it deleted, and its period would be one for the bucket's rule, not the project's choice.
The built-in store and an `http(s)://` store have no such rules at all, so Piper needs its own delete in any case.
One way for every store also means one preview and one text on the run.

**What is left below the object is the store's.** Piper cannot see these, and they cost space:

| Left over | When | Who removes it |
|---|---|---|
| Older versions of a deleted object | the bucket has versioning on: a delete only adds a marker | a lifecycle rule for noncurrent versions |
| Parts of an upload that was cut off | the server or a step died during a large upload | a lifecycle rule that aborts incomplete uploads |
| Objects under Object Lock | the bucket has a retention period | the store, when the period ends |

The guide gives these two rules ready to copy, and warns against a rule that expires current
objects under `projects/`: it would delete the model of a running service. Piper does not write rules
into the bucket: that needs rights over the whole bucket, which may hold other things, and another tool may
manage them.

System › Settings shows for an S3 store whether versioning is on, with "Deleted files stay as older versions until a
rule of the bucket removes them". If Piper may not read it (`s3:GetBucketVersioning`), it says "Unknown".

A store that refuses a delete, for want of a right, is an error of the pass: the run keeps its state, and
the page of the project and System › Settings show the message.

### Records

Finished run requests and notebook executions, delivered or disabled MLflow events, and the
histories of notebooks and services are lists of what happened. One setting,
`server.retention.record_ttl`, bounds them all, **90 days** by default. It replaces `notebook_history_ttl`
and `service_history_ttl`. Requests that wait for approval and undelivered events
are never deleted, nor is the last event of a run that is still there, as the next one takes its number from it.

Sign-in history and audit events answer who did what, so they have their own setting,
`server.retention.audit_ttl`, **365 days** by default. They are in the control plane, which
runs its own job for them.

### The page

**Data › Retention**, for every member of the project; only an admin can change it.

- The two periods: "Follow the installation (90 days)", "Never", or a number of days.
- What the chosen periods would delete now, before Save: "Files of 41 runs, the oldest from
  2 January. 12 runs. 3 are kept: 2 marked Keep, 1 in use." It changes with the number typed.
- Save asks for confirmation with these counts when something would be deleted at the next pass.
- The last pass: when it ran, what it deleted, and an error if there was one.

The page of a project shows what holds for the project. What holds for the installation is shown in the system
menu (next section), and "Follow the installation" links there for a system admin.

On a run: Keep, "Files are deleted on …" when a period applies, and, once they are gone,
"Files were deleted on … by the project's retention" in place of an empty list. The comparison of
an experiment says the same where it would show a file.

### In the settings of a Member

The periods of the config are each Member's own. System › Settings shows them, described by the modules here
([member-settings](member-settings.md)):

- **Database**: its size, for SQLite the free space inside the file, and whether that is returned: "Returned after each pass" or
  "Reused only", with the reason.
- **Retention**: the default periods, "Never" where one is off; the last pass: when, how much, an error; how many projects set
  their own periods.

The Home shows its own database and `audit_ttl` in the same form.

## Tree nodes changed

- [retention-deletion](../architecture/components.md#retention-deletion): the modules above, the two periods,
  hourly passes and their result.
- [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle): `keep` and `deletion`
  of a run; it no longer deletes runs.
- [logs-metrics](../architecture/components.md#logs-metrics): metrics are deleted with their run.
- [projects-auth](../architecture/components.md#projects-auth) and
  [federation](../architecture/components.md#federation): `audit_ttl`.
- [ui](../architecture/components.md#ui): the Retention page and the notes on a run.
- [deletion](../playbooks/backend/deletion.md): "row last"; the limitation about a run's leftover
  files goes. [storage](../playbooks/backend/storage.md): the work folder goes with the files.
- [log-metric-storage-backend](log-metric-storage-backend.md) §2.2 and §3: say that this changed.
- [store](../architecture/components.md#store): `ReleaseSpace`, and how a SQLite file is created.
- A new guide, `docs/guide/retention.md`.

## State: new or changed owners

| State | Owner | Parent |
|---|---|---|
| `runs.keep` | pipelines-lifecycle | the run |
| `runs.deletion`, `runs.files_deleted_at` | retention-deletion (`rundelete`), the only writer | the run |
| a run's files in store, cache and work | retention-deletion (`projectfiles`) deletes; the workers write | the run |
| `project_retention` (files days, run days, who and when; empty = follow the installation) | retention-deletion | the project, removed with it |
| the last pass of a project | retention-deletion, in the same row | the project |

The project's periods are in the execution database of the installation that owns it, since that
installation deletes. A Home only passes the page's requests on.

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest):

- `GET /retention` (viewer), `PUT /retention` (admin), `GET /retention/preview?files_days=&run_days=` (viewer).
- `PATCH /runs/{id}` takes `keep` next to `name` (member).
- A run answers `keep`, `deletion` and `files_deleted_at`; `GET /runs/{id}` also `retention`: when its files and when all of it goes, or what holds it.

Config: `record_ttl` and `audit_ttl` are new; `notebook_history_ttl` and `service_history_ttl`
are refused with a message that names `record_ttl`.

[contract-mcp](../architecture/components.md#contract-mcp): `piper_get_run` tells the state of the files, so
an agent does not take them for missing. An agent can neither change the periods nor Keep.

## Interactions with existing features

- [x] Project scoping: every row and route is under one project.
- [x] Deletion / cascade: `project_retention` goes with the project.
- [x] Status machines: `deletion` has one writer, `rundelete`. The status of a run does not change.
- [x] Runtimes: the same on all three. The work folder is empty where steps run in containers elsewhere.
- [x] Retention: this is it.
- [x] Auth / roles: viewer reads, member keeps, admin sets periods. Nothing goes to a workload.
- [x] Storage backend: `storage.DeletePrefix`, as now. Fewer calls to S3, since nothing is deleted twice.
- [x] Remote Member: the Member deletes; an older Member has no `/retention` and the page says so.

## Conflicts with principles and ADRs

None. P5 rejects sweeps that look for leftovers; there is none here, as the row that says what to delete is
removed last. ADR 0002 stays: no trash, and no Delete button for a run.

## Alternatives

- **Periods on by default** (GitHub Actions deletes artifacts after 90 days). A new installation could do
  it, but an upgraded one would lose results nobody agreed to lose.
- **One period for everything.** To free the disk, one would have to give up the comparison of old experiments.
- **A period for each experiment.** Finer, but one more place to look when something is gone. Keep covers the need.
- **Delete the work folder when a run ends.** It frees the most space at once, and nothing reads it after the
  run. It is also the only place to look at what a failed step wrote but did not upload. It can be added later.
- **Lifecycle rules in place of Piper's delete.** See "Piper's part and the store's".
- **Piper tags what is due, and a lifecycle rule deletes what is tagged.** This keeps the exceptions, but a tag is one
  request for each object where a delete takes 1000 in one, it works on S3 only, and the files go at a time Piper cannot name.
- **A setting for `VACUUM`, or a time of day for it.** Needed only if it stopped the server for long. In parts it does not.
- **`auto_vacuum=FULL`.** Every write that deletes would also move pages, at a time nobody chose.
- **A separate process that runs `VACUUM`.** SQLite would lock the server out while it runs, and someone has to install it.
- **Only a command, as MLflow's `gc`.** Somebody has to remember to run it.

## Test plan

**Random tests are worth it for the delete itself, and for paths.** The repository has none today. A mistake in the
delete cannot be undone, and it depends on the order of events, which written cases cover badly. A trial on the local
store, 80 lines, found within a second that it takes two different file names for one.

- **Random order of events** (`rundelete`), as a Go fuzz test whose input is a list of steps: finish a run, deploy, delete a service,
  Keep, Retry, change the period, let time pass, run a pass, fail at the n-th call, stop and start. A simple model
  in memory runs beside it. After each step: a held run is whole; nothing before its period is gone; the preview equals what the
  pass takes. After a pass without failures: no file, metric or folder without its run. It uses SQLite and the local store.
  Its kept inputs run with every `go test`, in seconds; a longer search runs before a release, not in CI for each change.
- **At the same time**: real goroutines for deploy, Retry, Keep and passes, with `-race`, on PostgreSQL, where they do run at once.
- **Every store the same** (`storage`): random keys, put, delete, list; the local store answers as the one in memory.
- **Paths** (`objectkey`): whatever comes in, the key and the local path stay under the project.
- No random tests for periods and routes: they take a few numbers, and tables of cases cover them.

The rest:

- `rundelete` alone, with small fakes for `Runs`, `Files` and `Metrics`: a failure at each call, then a pass that goes on.
- The list of tables that name a run, against the schema of both databases.

- Repository suites on both databases: the marking statement with every exception, batches, one project never touching another.
- `statsstore`: delete by run for the database, ClickHouse, Elasticsearch and InfluxDB.
- SQLite: a new and an old file get the mode, the file shrinks after a pass, a request between two parts is answered,
  a `VACUUM` that fails does not stop the start. PostgreSQL: the step changes nothing.
- Storage: a store that refuses a delete leaves the run as it is and the next pass goes on; versioning on, off and not readable.
- Routes: roles, wrong periods, the preview equal to what the pass then deletes.
- Playwright: set, preview, confirm, keep, a run whose files are gone.
- By hand on a copy of the demo: no metrics without a run, and the work folder gone.

## Rollout notes

- New migrations with three columns (`keep`, `deletion`, `files_deleted_at`) on `runs` and one table. Metrics already left without a run
  are removed once, in the same migration (built-in database only).
- With SQLite, the first start runs one `VACUUM` on each file. It needs as much free disk as the data in the file.
- With `run_ttl` or `artifact_ttl` set, work folders of old runs go at the first pass.
- `record_ttl` and `audit_ttl` start with 90 and 365 days: older records go at the first pass.

Order of work, each complete by itself:

1. **Structure, without a change for users**: `projectfiles`, `rundelete` and `retention` with results, taken out of
   `runlifecycle`, `execplane` and `projectcleanup`; the fuzz tests for stores and paths.
2. **The delete**: `deletion`, row last, metrics and work folders, hourly passes, `ReleaseSpace`; the random order of events.
3. **What is held**: the condition in one statement, Keep, the newest successful run, the refusals.
4. **Periods of a project**, the preview and the page.
5. **Records and the rest**: `record_ttl` and `audit_ttl`, their items in the system's settings, and the guide.
