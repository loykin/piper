# 0005. Artifact storage is configured only in the server config

- Status: Superseded in part by 0009
- Date: 2026-11-18

## Context

Artifact storage could be set in two places: the server config's `storage:`
block and `<data_dir>/storage.yaml`. Until 2026-08-29 the UI wrote that file
live through `PUT /api/storage/settings`; that write path was removed then
(ea892a6, 03686e7). The server still read an existing `storage.yaml` at
startup as an override of the `storage:` block. With two sources, it was
unclear which one was in effect, and a backend could change under existing
runs and artifacts.

## Decision

The server config's `storage:` block is the only storage configuration. The
startup read of `storage.yaml` was removed (748c1cc, 2026-11-19). If a
`<data_dir>/storage.yaml` exists, startup fails with a message to move it
(`refuseLegacyStorageFile`). Silently ignoring
it would switch the backend under an installation that relied on it.

## Alternatives considered

- **Keep reading the file as an override.** Rejected: two sources for one
  value, with a hidden precedence rule.
- **Ignore the old file.** Rejected: it silently changes where artifacts go.

## Consequences

- Changing storage means editing the server config and restarting.
- Follow-up structure (one backend, project-scoped keys) is tracked in
  [architecture/overview.md](../architecture/overview.md) §4.
- Rules: [storage playbook](../playbooks/backend/storage.md).
