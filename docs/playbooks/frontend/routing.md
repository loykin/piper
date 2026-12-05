# Routing and Route Loading

> Read this when: adding or renaming a route, breadcrumbs, or lazy loading.
> Parent: [components.md#ui](../../architecture/components.md#ui)

## Routing

- Navigate with `@/lib/router` (`useNavigate`, `useParams`, `useSearchParams`,
  `Link`) — string paths, one API. Only `App.tsx` (the route tree) and
  `lib/router.tsx` import `@tanstack/react-router`; ESLint enforces this.
- Create pages live at `…/new` (`/users/new`, `/projects/:project_id/schedules/new`),
  edit/sub-actions at `…/:id/<verb>` (`credentials/:name/rotate`,
  `pipelines/:id/deploy`). When renaming a route, keep the old path as a
  redirect (`RenamedRouteRedirect` in `App.tsx`) so bookmarks keep working.
- Every page sets `topBar={<PageTopBar left={<PageCrumbs items={…} />} />}`:
  the sidebar section, then ancestors as `{ label, to }` links, then the
  current page. Use `shared/components/PageCrumbs` rather than DesignKit's
  `PageBreadcrumb` — the latter renders plain `href`s that ignore the `/ui`
  router basepath.

```
/projects/:project_id/*   — project routes (most pages)
/projects/new             — project creation form
/users                    — system user list
/users/new                — system user creation form
/login                    — auth
/<page>                   — legacy unscoped paths (schedules, pipelines, …)
                            that redirect into the current project
```

Project routes are children of `projectRoute` in `App.tsx`. System routes are
children of `appLayoutRoute` and must not require a project ID.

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
