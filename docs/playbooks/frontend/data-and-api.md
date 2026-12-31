# Data and API Clients

> Read this when: fetching data, adding a feature `api.ts`/`hooks.ts`, query keys, or touching `openapi.gen.ts`.
> Parent: [components.md#ui](../../architecture/components.md#ui)

## API Clients (`lib/api.ts`)

Two clients. Every method (`get`, `getList`, `getPaged`, `getCursorList`,
`getText`, `post`, `upload`, …) goes through `fetchOk`, which handles a 401
by refreshing the session and retrying. Never call `fetch` for an API
address; only `features/auth/api.ts`, which makes the session, does:

```ts
// project-scoped — always pass projectId
import { projectApi } from '@/lib/api'
const data = await projectApi(projectId).get<T>('/notebooks')
projectApi(projectId).post('/notebooks', body)
projectApi(projectId).delete(`/notebooks/${name}`)

// system-scoped — no project prefix
import { api } from '@/lib/api'
const members = await api.getList<FederationMember>('/api/system/federation/members')
// one Member's system routes (backends, system credentials)
import { memberSystemPath } from '@/features/federation/api'
const backends = await api.get<MemberBackends>(memberSystemPath(memberId, '/backends'))
```

A Member's backends and system credentials belong to that
Member, not to the Home: a page that shows them takes a Member (a
`MemberSelect` over `useMemberChoices()`) and keys its queries by the
Member id. The directory carries each Member's connection state, polled:
only a `connected` Member can be picked (every call to another answers
503), the default is the Local Member when connected, otherwise the only
connected one (a project keeps its owner, so between several the person
chooses), and a page shows `choices.blockedReason` when none is
connected. A page that takes a Member from the URL does not call one that
is not connected (`memberUnavailableReason`); it says why instead
([design/federation.md#connection-state](../../design/federation.md#connection-state)). A project
page that needs the owning Member's settings (its runtime, whether MLflow
export is on) reads them through the project, as any viewer
(`useProjectSystemSettings()`, `GET /system-settings`); it never asks the
system routes, which are for system admins.

Never construct `/api/projects/${id}/...` URLs by hand — use `projectApi`.
A list endpoint that returns metadata in response headers (a truncation
flag, for example) uses `projectApi(id).getListWithHeaders<T>()`, never a
raw `fetch`. Map an expected non-2xx state by catching `ApiError` and
checking its `status` (`features/notebooks/api.ts` `listVolumeFiles`);
rethrow anything else. `lib/api.ts` reads every error body as the
generated `Error` schema (`ErrorBody`); `ApiError.message` is its `error`.
A resource the server serves as its own endpoint is read there, not
folded into another response: a run list row reads its steps through
`useRunSteps` (`GET /runs/{id}/steps`).

### Types vs. the OpenAPI spec

`lib/openapi.gen.ts` and `lib/projectRoles.gen.ts` are generated from
`docs/reference/openapi.yaml` — never edit them; run `pnpm gen:api` after
changing the spec. `projectRoles.gen.ts` (`scripts/gen-project-roles.mjs`)
holds every project operation's `x-piper-role` and every
`x-piper-browser-routes` entry (as `ANY <path>`); `test/project-roles.test.ts`
fails when it is stale. Feature `types.ts` stay
hand-written (the spec marks few fields required, so generated types would be
looser), but `src/openapi.contract.ts` makes `tsc` fail unless each feature
type that mirrors a `components.schemas` entry matches it both ways: no key
the spec lacks, no spec property the type lacks, and the same type for every
shared key (enums, element types and nested objects in full; only
optionality and null may differ). Every request and response body is a
schema, so every type an `api.ts` sends or reads as a body is a named
feature type with a `Check<Mirrors<…>>` line there: give a body built in
`api.ts` a type (`const body: PatchScheduleRequest = { enabled }`) rather
than an inline literal or `{ run_id: string }`. Fix a failure at the owner
(the feature type, or the spec and the Go type behind it), never with an
exception.

## Current Project ID

```ts
import { useProjectId } from '@/features/projects/context'
const projectId = useProjectId()
```

`useProjectId()` returns the project in the URL. Outside a project route
(system pages such as Users) it returns the last project route opened in
this tab (in memory, while it is still in the caller's list), else the
landing project: `default` if the caller is in it, else the first project in
the server's order. It returns `''` only when the caller has no project at
all — a Home without a Local Member starts with an empty directory, so pages
must handle `''`. System pages must not use it as "no project"; they call
`api` directly. `ProjectProvider` is keyed by user id and the auth context
clears the query cache when the user changes, so a second sign-in in the
same tab never sees the previous user's projects.

The caller's role there is `useProjectRole()` (the `role` field the server
puts on each listed project); ask `useCan()` rather than comparing it
([resource-pages](resource-pages.md#role-aware-actions)). What the caller
holds in their own name (an agent token) follows `useMembershipRole()`
instead (the `membership_role` field, `null` when not a member): a system
admin acts as admin without being a member. If the list fails
to load, `useProjectContext().error` is set (with `retry`) and the layouts
show the error, not "no access".

### Stale access

The UI's view of access has two cached sources: the project list (each
project's `role`) and the identity (`authKeys.me()`, `/api/auth/me`: the
system-admin flag). Neither is polled. One rule refetches them,
`refetchAccessOnDenied` in `features/projects/staleAccess.ts`, installed
on the QueryClient's `QueryCache` and `MutationCache` `onError` in
`main.tsx`: a 403 from any query or mutation refetches both; a 401 (signed
out in another tab) refetches the identity, which leads to the login page; a
404 from a
request under `/api/projects/` (`ApiError.url`) refetches the list, since
the project may be gone. `ProjectLayout`, `SystemLayout` and `useCan()` then
follow the new answer. A mutation that can change the caller's own access
(member update and remove) also invalidates `projectKeys.list()` on success.
Don't add a refetch, interval or special case of a page's own for roles.

Because the identity is a query, a `setUser` reaches components a render
later. So nothing navigates right after it: the login page leaves once
`user` is set, and `RoutedContent` sends a signed-out tab to `/login`.
The address that was asked for goes along as `/login?next=…` and opens after
sign-in (`features/auth/returnTo.ts`, which accepts only pages of this app).
Signing out in the tab leaves it out, so the next user starts from their own
landing page.

## Feature Hooks Convention

```ts
// Query keys always include projectId for project-scoped data
export const runKeys = {
  all:  (pid: string)              => ['runs', pid] as const,
  list: (pid: string, f?: Filter)  => ['runs', pid, 'list', f] as const,
  one:  (pid: string, id: string)  => ['runs', pid, id] as const,
}

// Hooks read projectId internally
export function useRuns(filter?: Filter) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.list(projectId, filter),
    queryFn:  () => api.listRuns(projectId, filter),
    enabled:  !!projectId,
  })
}
```

System-scoped hooks (system settings, users) use `api` directly and do not include `projectId` in the query key.

### Invalidating on Mutation Success

Always invalidate through a dedicated, genuinely-shorter key (`keys.all(pid)`
above), never by calling the specific-query key builder with a missing
optional argument:

```ts
// ✗ wrong — a builder like objects(pid, prefix?) called without the prefix
// produces ['storage', pid, 'objects', undefined]. React Query's
// invalidateQueries does prefix matching element-by-element, and
// undefined !== '' — so this silently fails to match a live key ending in ''.
onSuccess: () => qc.invalidateQueries({ queryKey: someKeys.objects(projectId) })

// ✓ correct — a key with no trailing optional param is a true prefix of every variant
onSuccess: () => qc.invalidateQueries({ queryKey: storageKeys.objectsAll(projectId) })
```

If a mutation's `onSuccess` invalidates a list query that takes an optional
filter/prefix/cursor argument, the key builder it invalidates through must not
take that argument at all — add a separate `xAll(pid)` builder rather than
calling `x(pid)` and relying on the trailing `undefined` to partial-match.
