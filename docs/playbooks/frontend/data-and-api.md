# Data and API Clients

> Read this when: fetching data, adding a feature `api.ts`/`hooks.ts`, query keys, or touching `openapi.gen.ts`.
> Parent: [components.md#ui](../../architecture/components.md#ui)

## API Clients (`lib/api.ts`)

Two clients. Their JSON methods (`get`, `getList`, `getPaged`,
`getCursorList`, `post`, …) go through `fetchOk`, which handles a 401 by
refreshing the session and retrying. `upload()` and `raw()` call `fetch`
directly and get no refresh:

```ts
// project-scoped — always pass projectId
import { projectApi } from '@/lib/api'
const data = await projectApi(projectId).get<T>('/notebooks')
projectApi(projectId).post('/notebooks', body)
projectApi(projectId).delete(`/notebooks/${name}`)

// system-scoped — no project prefix
import { api } from '@/lib/api'
const members = await api.getList<FederationMember>('/api/system/federation/members')
// one Member's system routes (settings, storage settings, system credentials)
import { memberSystemPath } from '@/features/federation/api'
const settings = await api.get<SystemSettings>(memberSystemPath(memberId, '/settings'))
```

A Member's settings, storage settings and system credentials belong to that
Member, not to the Home: a page that shows them takes a Member (a
`MemberSelect` over `useMemberChoices()`) and keys its queries by the
Member id. The directory carries each Member's connection state, polled:
only a `connected` Member can be picked (every call to another answers
503), the default is the Local Member when connected, otherwise the first
connected one, and a page shows `choices.blockedReason` when none is
connected. A page that takes a Member from the URL does not call one that
is not connected (`memberUnavailableReason`); it says why instead
([design/federation.md#connection-state](../../design/federation.md#connection-state)). A project
page that needs the runtime reads the owning Member's settings
(`useProjectSystemSettings()`).

Never construct `/api/projects/${id}/...` URLs by hand — use `projectApi`.
A list endpoint that returns metadata in response headers (a truncation
flag, for example) uses `projectApi(id).getListWithHeaders<T>()`, never a
raw `fetch`. Map an expected non-2xx state by catching `ApiError` and
checking its `status` (`features/notebooks/api.ts` `listVolumeFiles`);
rethrow anything else.

### Types vs. the OpenAPI spec

`lib/openapi.gen.ts` is generated from `docs/reference/openapi.yaml` — never edit it;
run `pnpm gen:api` after changing the spec. Feature `types.ts` stay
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
(system pages such as Users) it falls back to the `default` project, or the
first project, and returns `''` only when there is no project at all — a
Home without a Local Member starts with an empty directory, so pages must
handle `''`. System
pages must not use it as "no project"; they call `api` directly.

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
