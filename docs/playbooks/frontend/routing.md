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
- Every page sets `topBar={<PageTopBar left={<PageCrumbs items={…} />} />}`.
  `PageCrumbs` starts the trail from the sidebar: the current route's nav
  group and nav item (`nav.ts` `navLocation`), the item linked when the page
  is below it. `items` is only what is below the nav item: a detail name,
  "New …", "Edit", a tab, as `{ label, to }` links for ancestors. Never pass
  a group or item label; `nav.test.ts` fails if a page does, or if a routed
  page is not under exactly one nav item, and `e2e/page-conventions.spec.ts`
  checks every route's first two crumbs against the sidebar. Project
  creation (`/projects/new`) has no nav item, so its crumbs are its `items`
  alone. Use `shared/components/PageCrumbs` rather than DesignKit's
  `PageBreadcrumb` — the latter renders plain `href`s that ignore the `/ui`
  router basepath.

```
/projects/:project_id     — a project; opens its Templates (`ProjectHome`, the only place that names the page)
/projects/:project_id/*   — project routes (most pages)
/projects/new             — project creation form
/users                    — system user list
/users/new                — system user creation form
/federation/members       — system: Members of this Home
/settings                 — system: what the Home and each Member run with, storage credentials
/login                    — auth: sign-in, sign-up, first-run setup
/password                 — the signed-in user's password (account menu)
```

A user whose password somebody else chose gets `ForcedPasswordPage` from
`AppLayout` on every route: the server refuses all their other requests.

Project routes are children of `projectRoute` in `App.tsx`. System routes
(`projects/new`, `users`, `users/new`, `federation/members`, `settings`) are
children of `systemRoute` and must not require a project ID. Its component,
`SystemLayout`, renders "System Admin Required" unless `useIsSystemAdmin()`.

`projectRoute`'s component is `ProjectLayout`: a project not in the caller's
project list renders "No Access to This Project", and a route whose
`staticData.requires` (a `ProjectOperation`), or else its sidebar item's
`requires`, the caller's role does not allow renders "Role Required". Every create/edit project route (path ending
`new`, `edit`, `rotate`, `deploy`, `editor`) declares `requires`
(`test/role-gates.test.ts`); see
[resource-pages](resource-pages.md#role-aware-actions). If the project list
fails to load, `ProjectLayout` and the root redirect show the load error with Retry, never
the no-access notice.

A page under a sidebar item whose `capability` the server lacks (`nav.ts`
`unavailablePage`, the sidebar's own rule) renders "Not Available on This
Server" when opened by URL, so it never calls an API the server did not
register. Give a new page that needs a capability that capability on its
sidebar item; never a check of its own. When only some pages under an item
need it, list them in the item's `gated` (`{ to, label, capability }`: `to`
and everything below it): Agent Access is always there, but its token pages
(`agents/tokens/…`) need `agent_tokens`. A page that links to a gated page
asks `unavailablePage` for the link's path and leaves the link and the
calls behind it out (the Connect tab in trusted mode).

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
