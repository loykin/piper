# Routing and Route Loading

> Read this when: adding or renaming a route, breadcrumbs, or lazy loading.
> Parent: [components.md#ui](../../architecture/components.md#ui)

## Routing

- Navigate with `@/lib/router` (`useNavigate`, `useParams`, `useSearchParams`,
  `Link`) — string paths, one API. Only `App.tsx` (the route tree) and
  `lib/router.tsx` import `@tanstack/react-router`; ESLint enforces this.
- Create pages live at `…/new` (`/users/new`, `/projects/:project_id/schedules/new`),
  edit/sub-actions at `…/:id/<verb>` (`credentials/:name/rotate`,
  `pipelines/:id/deploy`). When renaming or removing a route, delete the
  old path in the same change — no redirect (pre-release, [ADR
  0008](../../decisions/0008-no-pre-release-compatibility.md)). An unknown
  path, project-scoped or not, renders the 404 page.
- Every page sets `topBar={<PageTopBar left={<PageCrumbs items={…} />} />}`:
  the page's sidebar group label from `nav.ts`, then ancestors as `{ label, to }` links, then the
  current page. Use `shared/components/PageCrumbs` rather than DesignKit's
  `PageBreadcrumb` — the latter renders plain `href`s that ignore the `/ui`
  router basepath.

```
/projects/:project_id/*   — project routes (most pages)
/projects/new             — project creation form
/users                    — system user list
/users/new                — system user creation form
/federation/members       — system: Members of this Home
/backends                 — system: artifact store, stats, storage credentials
/login                    — auth
```

Project routes are children of `projectRoute` in `App.tsx`. System routes are
children of `appLayoutRoute` and must not require a project ID.

## Sidebar

The sidebar is `navGroups()` in `frontend/src/nav.ts` (pure data, rendered by
`App.tsx`). Every page reachable from the sidebar is in exactly one group:
Development, Pipelines, Service, Data, Infrastructure, System. System pages
(`system: true`, not project-scoped, system admins only) are only in System,
and System holds nothing project-scoped. `nav.test.ts` checks these rules,
unique labels, and that every item's `to` is a registered route.

## Route Loading

- Use TanStack Router's `lazyRouteComponent`, not `React.lazy`, for routed
  pages so the router can preload route modules.
- Configure intent preloading and preload imperative sidebar destinations on
  pointer/focus intent.
- Keep the application shell and sidebar outside the page-level `Suspense`
  boundary. A lazy page must never replace the entire application with a
  loading message.
- Delay the page fallback briefly so cached or fast route modules do not flash
  a transient loading state.
- During authentication bootstrap, render a stable content skeleton instead of
  returning `null`.
- Apply the saved/system theme in `index.html` before the first paint. Do not
  force a temporary theme in `main.tsx`.
