# Data and API Clients

> Read this when: fetching data, adding a feature `api.ts`/`hooks.ts`, query keys, or touching `openapi.gen.ts`.

## API Clients (`lib/api.ts`)

Two clients, both handle 401 refresh automatically:

```ts
// project-scoped — always pass projectId
import { projectApi } from '@/lib/api'
const data = await projectApi(projectId).get<T>('/notebooks')
projectApi(projectId).post('/notebooks', body)
projectApi(projectId).delete(`/notebooks/${name}`)

// system-scoped — no project prefix
import { api } from '@/lib/api'
const settings = await api.get<SystemSettings>('/api/system/settings')
```

Never construct `/api/projects/${id}/...` URLs by hand — use `projectApi`.

### Types vs. the OpenAPI spec

`lib/openapi.gen.ts` is generated from `docs/reference/openapi.yaml` — never edit it;
run `pnpm gen:api` after changing the spec. Feature `types.ts` stay
hand-written (the spec marks few fields required, so generated types would be
looser), but `src/openapi.contract.ts` makes `tsc` fail when a feature type
has a field the spec doesn't document. When you add a response type that has a
spec schema, add one `Check<Documented<…>>` line there.

## Current Project ID

```ts
import { useProjectId } from '@/features/projects/context'
const projectId = useProjectId()
```

System pages (Users) have no project — `useProjectId()` returns `''` there.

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
// ✗ wrong — objects(pid) with no prefix arg produces ['storage', pid, 'objects', undefined].
// React Query's invalidateQueries does prefix matching element-by-element, and
// undefined !== '' — so this silently fails to match the live query key
// ['storage', pid, 'objects', ''] used by useStorageObjectsPaged(..., '').
onSuccess: () => qc.invalidateQueries({ queryKey: storageKeys.objects(projectId) })

// ✓ correct — a key with no trailing optional param is a true prefix of every variant
onSuccess: () => qc.invalidateQueries({ queryKey: storageKeys.objectsAll(projectId) })
```

If a mutation's `onSuccess` invalidates a list query that takes an optional
filter/prefix/cursor argument, the key builder it invalidates through must not
take that argument at all — add a separate `xAll(pid)` builder rather than
calling `x(pid)` and relying on the trailing `undefined` to partial-match.
