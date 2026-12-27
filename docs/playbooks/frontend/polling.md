# Polling Queries

> Read this when: a hook uses `refetchInterval` or a page shows live status.
> Parent: [components.md#ui](../../architecture/components.md#ui)

React Query distinguishes two loading states:

| Property | True when | Use for |
|----------|-----------|---------|
| `isLoading` | initial fetch only (no cached data) | full skeleton |
| `isFetching` | any fetch in progress incl. refetch | subtle indicator |

**Rules for hooks that use `refetchInterval`:**

0. Poll only genuinely live status/monitoring resources. Catalog and
   configuration resources such as pipeline templates must rely on mutation
   invalidation and normal stale/refocus behavior instead of interval polling.
   A list that grows without the page doing it (an agent's request, an
   export) polls at a fixed interval. A condition on its rows never sees the
   first one.
1. Use `backgroundPolling()` from `lib/query.ts` for fixed intervals, or
   `backgroundPollingNotifications` for state-dependent intervals. Do not
   duplicate `refetchInterval`/`notifyOnChangeProps` boilerplate in hooks.
2. Never pass `isLoading={isLoading}` to `DataGrid` on monitoring/status pages — the skeleton will flash on every poll. Omit the prop; the DataGrid shows the empty/data state immediately and updates silently.

```ts
// hooks — polling query
import { backgroundPolling } from '@/lib/query'

export function useServices() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.list(projectId),
    queryFn: () => api.listServing(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

// page — no isLoading on DataGrid for polling sections
<DataGrid
  data={data}
  columns={columns}
  // isLoading omitted — monitoring pages show empty state immediately
  emptyMessage="No services deployed."
  ...
/>
```

Without `notifyOnChangeProps`, each poll fires two re-renders (`isFetching` true → false) which propagate into DataGrid internals and cause visible flicker. React `<StrictMode>` (dev only) amplifies this by remounting components, making the skeleton re-appear on each cycle.
