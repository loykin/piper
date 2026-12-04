# 0005. Artifact storage is configured only in the server config

- Status: Accepted
- Date: 2026-11-18

## Context

Artifact storage could be set in two places: the server config's `storage:`
block and a live-edited `<data_dir>/storage.yaml` written from the UI. With two
sources, it was unclear which one was in effect. A backend could also change
under existing runs and artifacts.

## Decision

The server config's `storage:` block is the only storage configuration. The
live-edit path was removed. If a `<data_dir>/storage.yaml` exists, startup
fails with a message to move it (`refuseLegacyStorageFile`). Silently ignoring
it would switch the backend under an installation that relied on it.

## Alternatives considered

- **Keep live editing and treat the file as an override.** Rejected: two
  sources for one value, with a hidden precedence rule.
- **Ignore the old file.** Rejected: it silently changes where artifacts go.

## Consequences

- Changing storage means editing the server config and restarting.
- Follow-up structure (one backend, project-scoped keys) is tracked in
  [architecture/overview.md](../architecture/overview.md) §4.
- Rules: [storage playbook](../playbooks/backend/storage.md).
