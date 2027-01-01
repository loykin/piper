# Settings of a Member, to read

> Status: Implemented. How it works now is in
> [federation](../architecture/components.md#federation).

## Problem

To know how a Member is set up, one had to log in to its host and read its file. System › Backends
showed its store and metric backend, and not its database or when it deletes data. Each new value needed a
field in the Go type, the OpenAPI schema, the TypeScript type and the page.

## Non-goals

- Changing settings in the UI. A Member's file is written by whoever runs its host, and counts from the next start.
- Keys of a Member's own stores in the database. They are in its config or its environment, as those of its database are.
- Every key of the file. The file is the place to read all of it.
- Settings kept or pushed by the Home.

## Design

Each Member owns its settings. The Home stores no copy: it relays
`/api/system/federation/members/{m}/settings` for system admins, and answers `GET /api/system/settings` for its own.

The answer is a list of sections, each with a title, items of a label, a value and, where these do not say enough, a help text, and a state where something can
fail while the server runs (`internal/settings`). The page draws them and knows none by name.

| Part | Tells |
|---|---|
| `cmd/piper/config` | what is set: addresses, runtime, and when data is deleted |
| `storage` | the store: folder and free disk, or bucket, endpoint and versioning |
| `store` | the database: kind, place, size |
| `statsstore` | where metrics are, and what waits to be written |

`Describe` is part of `storage.Store`, so a new kind of store cannot be added without it. No secret is told, not even
that it is set; an address loses its password and every query parameter that is not known to be harmless.

**System › Settings** has two tabs, *Members* with a chooser and *Home*. Read-only.

## Alternatives

- **A table of every key with its label, default and key name.** Built first. Most rows were defaults nobody had touched, and
  the page needed a switch to hide them.
- **The Home collects and keeps the settings.** A copy goes stale, and it would look as if they could be changed there.
- **The config file as text.** One missed secret is shown to everyone.

## Test plan

- No secret's value in the answer or in `piper config show`, with every secret set to a marker and found by its name.
- `Describe` in the common store tests, for each store; SeaweedFS with versioning on and off.
- A remote Member answers its own values. A project admin gets 403.
- Playwright: choose a Member, see its values change.
