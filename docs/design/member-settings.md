# Settings of a Member, to read

> Status: Implemented. How it works now is in
> [federation](../architecture/components.md#federation).

## Problem

The config file has 81 keys. System › Backends shows about five of them for a Member: the store's address, its credential,
whether a token is set, the metric backend, and the runtime on another page. The database, the periods after which data is deleted, the limits of notebooks, the
schedule policy, the namespaces and images of Kubernetes are not shown anywhere. To know how a Member is
set up, one has to log in to its host and read its file, and defaults are not in that file.

Adding fields to `MemberBackends` one by one repeats the cause: the answer is a fixed shape, so each new key needs the
Go type, the OpenAPI schema, the TypeScript type and the page, and a forgotten one is noticed by nobody.

## Non-goals

- Changing settings in the UI. A Member's file is written by whoever runs its host, holds secrets, and counts from the next start.
- Settings kept or pushed by the Home. See below.
- One table over all Members.

## Design

### Each Member owns its settings

A Home does not know a Member's settings and stores no copy. It has the relay
`/api/system/federation/members/{m}/…` already, for system admins, and passes the question on. The Local Member
answers in the same way. The Home has settings of its own (sign-up, its database, the tunnel) and answers only these.

So a value is always the one that Member runs with, and Members of different versions can answer different items.

### The answer is a list, not a fixed shape

```go
// internal/settings: knows no module and no page
type Section struct {
	Title  string  // two parts that use the same title fill one section
	Health *Health // for what can fail while the server runs
	Items  []Item
}
type Item struct {
	Key     string // the config key to change; empty for a fact such as a size
	Label   string
	Value   value  // a type of its own: made by Text, Duration, Bytes, Address, Secret, …
	Default bool   // nobody set it
	Always  bool   // worth seeing also as a default
}
```

The page draws sections and items and knows none by name. A new key, or a new backend with facts of its own,
appears without a change in the Home or the page, also when the Member is newer than the Home.

`Value` has no setter that takes a secret: `Secret` takes only whether it is set, and `Address` removes a password and every
query parameter that is not on a list of harmless ones.

### Who describes what

| Part | Describes | Why there |
|---|---|---|
| `cmd/piper/config` | what is configured: one table with each key's section and label, once at the start | it owns the keys, their defaults and the split into `ExecutionPlaneKeys` and `ControlPlaneKeys` |
| each store (`storage`) | its own facts: S3 bucket, region, endpoint, versioning; the local one its folder and free disk; HTTP its address | only the store knows them |
| `store` | database, size, free space inside a SQLite file | as above |
| `statsstore` | metric backend, what waits in the spool | as above |
| `retention` | the last pass and its error | as above |
| `execplane`, `controlplane` | nothing: each puts the parts of its plane together | they compose |

`Describe(ctx) []settings.Item` is part of `storage.Store`, not an optional extra, so a new kind of store cannot be added without it.
`storageScheme` in `execplane` goes away.

**No key is forgotten.** A test walks the config type and fails for a key that is not in the table. `piper config show` hides what the same
table calls a secret; its own list had missed the enrollment tokens and the connection strings. A key is shown, shown as
"set" (a secret), or left out with a reason. Whose a key is follows from `ExecutionPlaneKeys` and `ControlPlaneKeys`; what both read is told by the Home, or by a Member that is alone.

### S3 and other stores

S3, and what speaks its protocol, is one of the stores behind `storage.Store`, and deleting goes through `Delete` for all. S3
refuses single keys in a request that succeeds; the store reports that as an error already.

Two places outside `storage` still ask "is this the local store?" by its Go type (`agent.runner`, `access.HostFolders`). What
they mean is "is this folder on this host already?". That becomes a question to the store, `HostFolder(key) (path string, ok bool)`,
answered with no by S3 and HTTP. After that nobody outside `storage` names a kind of store except where its credential is put in at the start.

What differs for S3 is shown as items, not handled as cases: versioning on, off or unknown, with what it means
for deleted files ([data-retention](data-retention.md)).

The tests use an S3 imitation in memory. It does not show how real servers treat versioning or refuse a delete, so
the common store tests also run against SeaweedFS in CI.

### The page

**System › Backends** becomes **System › Settings** with two tabs. *Members* has a chooser for the Member, its sections, and
its storage credentials, now always: they are needed before a store can use them. *Home* has the Home's own sections. Sections with a state come first. An item shows its value, and its key when pointed at. What nobody set is left out until **Show Defaults**, except what the server marks as worth seeing, such as when data is deleted. Read-only, with one
line that says where to change it.

A Member that cannot be reached: "Not connected", as now. One without the route: "This Member runs an older version of Piper".

## Tree nodes changed

- [ui](../architecture/components.md#ui), [federation](../architecture/components.md#federation),
  [store](../architecture/components.md#store), [logs-metrics](../architecture/components.md#logs-metrics).
- [storage](../playbooks/backend/storage.md): `Describe` and `HostFolder` of a store.

## State: new or changed owners

None. Nothing is stored.

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest), both for system admins only:

- `GET /api/system/federation/members/{m}/settings` replaces `…/backends`.
- `GET /api/system/settings` answers the Home's own.

`GET /api/projects/{p}/system-settings` stays. Forms decide by it (runtime, namespaces), so it has fixed fields and is open to viewers.

## Interactions with existing features

- [x] Project scoping: system routes, no project's data.
- [x] Auth / roles: system admins only, since addresses of internal hosts are in it.
- [x] Remote Member: the same relay.
- [x] Retention: its periods and last pass are items here. The defaults belong to the Member; only `audit_ttl` is the Home's.

## Conflicts with principles and ADRs

None.

## Alternatives

- **More fields in `MemberBackends`.** Four places for each key, and a newer Member's keys are dropped by an older Home.
- **The Home collects and keeps the settings.** A copy goes stale, and it would look as if they could be changed there.
- **The config file as text.** Shows no defaults, nor what environment variables changed, and one missed secret is shown to everyone.

## Test plan

- Every config key is in the table, with its plane. No secret's value in the answer, with every secret set to a marker.
- `Describe` in the common store tests, for each store; SeaweedFS with versioning on and off, an imitation where it is not readable.
- A Home shows a section it does not know. A remote Member answers its own values, not the Home's. An older Member gives the notice.
- Roles: a project admin gets 403.
- Playwright: choose a Member, see its values change.

## Rollout notes

`…/backends` goes away with the page that used it. No migration.

Order of work: `settings`, `Describe` and `HostFolder`, then the routes, then the page. It needs nothing of data-retention, which
adds its items later.
