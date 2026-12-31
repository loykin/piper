# Reusing what a step's prepare made

> Status: Implemented. The tree holds the lasting rules:
> [pipelines-agent](../architecture/components.md#pipelines-agent),
> [retention-deletion](../architecture/components.md#retention-deletion),
> [pipelines playbook](../playbooks/backend/pipelines.md#step-contract) and the
> [user guide](../guide/prepare.md#reuse-what-prepare-made). This doc keeps only why.

## Problem

On bare metal every run of a Notebook or Python task made its own `.venv`. With
matplotlib that took about 11 s and 236 MB per run, and the folder stayed with the run.
Six runs of a sweep at once took 55 s, most of it the same installation six times.

## Non-goals

- No package manager in the core ([ADR 0003](../decisions/0003-executor-knows-no-tools.md)).
- Nothing kept in containers: the image is where their packages belong.
- No size limit, and no list of the directories in the UI.
- Notebooks, services and TensorBoards keep their own `prepare`.

## Key choices and why

- **The step asks for it, and the commands write to a named directory.** The core cannot
  know what `prepare` changed, so it keeps only what a step put in `$PIPER_PREPARED_DIR`.
  A pipeline without `run.reuse_prepare` runs as before.
- **The name comes from what the commands name.** Commands, files, variables and programs
  are found in their text, so a changed `requirements.txt` or Python makes a new
  directory without a list to keep. The alternative, a list of files in the YAML, is
  silently wrong when one is forgotten. A word that happens to name a file costs at most
  one more installation.
- **A directory of its own, not a copy or a link to `.venv`.** The scripts of a venv hold
  its absolute path, so it must be used where it was made.
- **File locks, no table.** Each step is a process of its own that outlives the server. The
  kernel frees the lock of one that dies, and a directory is complete only with its mark,
  so nothing is repaired after a crash.
- **Seven days since the last use**, not since it was made: what a daily schedule uses
  never goes, what an old template used does.

## Interactions with existing features

- Scoping: one folder per project, never shared, as a project's step could change it.
- Deletion: with the project (`projectfiles.Files.DeleteProject`). Runs do not own it.
- Runtimes: bare metal keeps it. In a container the variable names a temporary directory.
- Remote Member: the directory and `runtime.baremetal.prepared_ttl` are the Member's.
- Existing templates keep their own `.venv` until reuse is turned on in the editor.

## Alternatives

- One environment per pipeline or notebook: its packages would depend on what ran before.
- Only a shared pip cache: pip has one already; making the venv and unpacking is the cost.
