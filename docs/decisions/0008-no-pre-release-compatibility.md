# 0008. Pre-release: no compatibility for data, config or stored specs

- Status: Accepted
- Date: 2026-12-05

## Context

Piper is in development and has no released installations to keep working.
The structural changes in the [overview](../architecture/overview.md#8-order)
change the shape of stored state: storage keys gain `projects/<p>/`, and
stored YAML changes (runs, schedules' `pipeline_yaml`, services, templates
with `snapshot_prefix`). Carrying the old shapes would mean a second read
path for every one of them.

## Decision

No compatibility for pre-release data, config or stored specs. No
migration, and no detection or check code for old shapes. An existing
installation starts fresh: delete `data_dir` and the database.

The principle behind it: a wrong structure is replaced at its owner and
the old path is removed in the same change. No wrappers, fallbacks, dual
reads or guards around a wrong structure, and no tech debt left behind
([overview P5](../architecture/overview.md#1-principles-and-sources)).

This ADR does not supersede [ADR 0005](0005-storage-configured-in-one-place.md):
its startup refusal of `storage.yaml` stays until an ADR supersedes 0005.

## Alternatives considered

- **One-time migration.** Rewrite stored keys and YAML at upgrade.
  Rejected: migration code for installations that do not exist, which must
  be tested and then carried.
- **Dual read.** Read the new shape, fall back to the old one. Rejected: a
  permanent hidden rule in every reader, and a bypass around project
  isolation ([ADR 0007](0007-projects-isolate-workload-data.md)), since an
  old unprefixed key is reachable without a project.

## Consequences

- Restructuring changes land as one change per owner: the new structure and
  the removal of the old path together.
- Once Piper is released, compatibility becomes a new decision, made in a
  new ADR.
