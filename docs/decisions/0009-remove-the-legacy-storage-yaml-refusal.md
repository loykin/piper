# 0009. Remove the legacy storage.yaml refusal

- Status: Accepted
- Date: 2026-12-05

## Context

[ADR 0005](0005-storage-configured-in-one-place.md) made the server config's
`storage:` block the only storage configuration. It also kept a guard for
installations that still had the file the removed live-edit path used to
write: if `<data_dir>/storage.yaml` existed, startup failed with a message
to move it.

That guard is detection code for pre-release data. [ADR 0008](0008-no-pre-release-compatibility.md)
decided that Piper keeps no compatibility for pre-release data, config or
stored specs, and no detection or check code for old shapes: an existing
installation starts fresh ([overview §7 D4](../architecture/overview.md#7-decisions)).
ADR 0008 left the refusal in place only because ADR 0005 had decided it.

## Decision

Remove the startup refusal of `<data_dir>/storage.yaml`. Piper does not
look for the file; it is an unknown file in `data_dir` like any other.
This supersedes the refusal part of ADR 0005. Its decision that the
`storage:` block is the only storage configuration stands.

## Alternatives considered

- **Keep the refusal.** Rejected: it exists only for installations made
  before the write path was removed, and ADR 0008 decided there are none to
  support. It is a check for an old shape, carried in every startup.

## Consequences

- Startup no longer stats a file in `data_dir` that nothing writes.
- An installation that still has a `storage.yaml` from before 2026-08-29
  runs on its `storage:` block; per ADR 0008 such an installation starts
  fresh anyway.
- Rules: [storage playbook](../playbooks/backend/storage.md).
