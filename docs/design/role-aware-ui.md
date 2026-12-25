# Role-aware UI

> Status: Implemented. The tree and playbooks now hold the lasting rules:
> [components#projects-auth](../architecture/components.md#projects-auth),
> [components#ui](../architecture/components.md#ui),
> [api-conventions#project-roles](../playbooks/backend/api-conventions.md#project-roles),
> [resource-pages#role-aware-actions](../playbooks/frontend/resource-pages.md#role-aware-actions).

## Problem

- The UI shows every New/Run/Delete/Stop/Edit control to every role. Only
  MLflow and MCP execution approval are gated, through `useCanAdminProject`,
  which finds the user's role by downloading the member list.
- The UI never learns the caller's role: `GET /api/projects` carried none.
- After signing out and in as another user in the same tab, the React Query
  cache still holds the previous user's project list, so a viewer lands on a
  project they cannot open. For a non-admin the server built the list by
  iterating a Go map, so its order (and the client's `projects[0]` landing)
  was random.
- Opening Users, Backends or Federation switches the project selector to
  Default: the current project is derived only from the route.
- `POST /viewers/{id}/stop` was open to viewers (backlog 5a): routes below
  member relied on the Home's viewer floor, and nothing recorded or tested
  each route's intended role.
- Role strings had no owner (`auth.roleStringToProjectRole`, unknown →
  viewer; member add/update did not validate), and the system-admin check
  had three copies.

## Non-goals

- No new roles, permissions or per-resource ACLs.
- No server-sent capability set or new endpoint.
- No read-only notebook preview for viewers (JupyterLab stays member).
- No remembering the last project across reloads (in memory only).

## Design

The server is the only enforcer and the only author of the role table. The
UI reads two facts — the caller's role in the project and the minimum role
of each API operation — and computes `can(op)`. Neither is restated by hand.

Server:

1. `security.ProjectRole` owns its names: `String()` and
   `ParseProjectRole`. The auth provider and the member handler use them;
   member add/update answer 400 on an unknown role.
2. `GET /api/projects` and `GET /api/projects/{p}` return `role`, the role
   the server enforces for the caller: `admin` for a system admin and in
   trusted mode. The list is the directory in its own order (oldest first),
   filtered to the caller's memberships unless the Authorizer says system
   admin; `ListProjectRoles` returns memberships only (no "nil means all").
   `get` is behind `project.Require(…, viewer)`, so an unknown project is
   404 before 403.
3. One guard, `security.RequireSystemAdmin(authorizer)`, for project
   create/delete, users, federation and the Member system relay.
4. Every operation under `/api/projects/{project_id}/` in
   [openapi.yaml](../reference/openapi.yaml) declares `x-piper-role`. The
   browser proxies and MCP, which the spec does not document as operations,
   declare theirs in the spec's top-level `x-piper-browser-routes`
   (`path`, `role`). The contract test and the UI's generated table read
   both from the spec.
5. Viewer stop is member; open, list, get and proxy stay viewer.

Frontend:

1. `pnpm gen:api` also generates `src/lib/projectRoles.gen.ts` from
   `x-piper-role` (`'POST /runs': 'member'`, …) and `x-piper-browser-routes`
   (`'ANY /notebooks/{name}/proxy/{path}': 'member'`, …); `ProjectOperation`
   is its key type, so a removed route fails `tsc`.
2. One owner of "my role here": `useProjectRole()` reads `role` from the
   project list; `useCan()(op)` compares ranks. Ownership rules stay where
   the server keeps them (execution cancel: `can(op) && (admin || own)`).
3. One owner of "system admin": `useIsSystemAdmin()` in the auth context
   (`authentication === false || user.system_admin`). It replaces the four
   hand-written checks.
4. Delete `useCanAdminProject`, the `canAdmin` props, the trusted-mode
   locals and the dead `useStopViewer`.
5. An action the role does not allow is not rendered; a control that also
   shows a value (execution policy, member role) renders disabled.
6. Create/edit routes declare `staticData.requires: ProjectOperation`; a
   project layout shows a notice for a project not in the list or an
   operation the role does not allow.
7. A stale view of access refetches itself, by one rule
   (`features/projects/staleAccess.ts`, installed on the QueryClient's query
   and mutation caches in `main.tsx`): any 403 refetches the project list
   and the identity (`/api/auth/me`, a query under `authKeys.me()`); a 401
   refetches the identity, which leads to the login page; a 404 on a request under `/api/projects/` refetches the project list. A role
   change, a removal or a deleted project therefore shows at the caller's
   next refused call — the buttons go, or `ProjectLayout` shows its notice —
   with no polling. Member update and remove also refetch the list, for a
   project admin changing their own role. A project list that fails to load
   shows the load error with Retry, not "no access".
8. System routes (project create, users, Members of the Home, backends) sit
   under one `SystemLayout` that shows a notice unless `useIsSystemAdmin()`.
   A page whose sidebar item needs a server capability the server lacks
   (users, members in trusted mode) shows a notice when opened by URL; the
   check is the sidebar's own (`nav.ts` `unavailablePage`).
9. When the user id changes, the auth context clears the query cache and the
   project provider is keyed by user id. The provider remembers the last
   project route in memory, so system pages keep the selector. Landing:
   `default` if listed, else the first project in server order.

Auth-off mode needs no UI branch for project roles: the server answers
`role: "admin"` everywhere.

## Tree nodes changed

- [projects-auth](../architecture/components.md#projects-auth): role names,
  role on project responses, the system-admin guard, the route-role table.
- [viewers](../architecture/components.md#viewers): stop is member.
- [contract-rest](../architecture/components.md#contract-rest):
  `Project.role`; `x-piper-role` on every project operation.
- [ui](../architecture/components.md#ui): role hook, generated table, project
  and system layouts, the stale-access refetch rule.
- Leaves: [api-conventions#project-roles](../playbooks/backend/api-conventions.md#project-roles)
  (added); frontend `resource-pages`, `routing`, `data-and-api`, `testing`.

## State: new or changed owners

No stored state. `Project.role` is computed per request by the
Authorizer. The route-role table's owner is openapi.yaml; the frontend copy
is generated from it.

## Interfaces changed

[contract-rest](../architecture/components.md#contract-rest): `Project`
gains required `role` (`ProjectRole`); every project operation gains
`x-piper-role`, and the spec gains top-level `x-piper-browser-routes` for
the proxies and MCP. Producer: `internal/project`, the domain handlers' guards.
Consumer: the UI.

## Interactions with existing features

- [x] Project scoping: unchanged; `GET /api/projects/{p}` now answers 404
  for an unknown project before the role check.
- [x] Deletion / cascade: no.
- [x] Status machines: no.
- [x] Runtimes: no.
- [x] Retention: no.
- [x] Auth / roles: viewer stop moves to member; no other route's role
  changes (the table records what the guards already enforced).
- [x] Storage backend: no.
- [x] Remote Member: the role on the Home's list is the one the Home signs
  into every relayed call, and the Member re-checks it per route, so the UI
  and a remote Member agree.

## Conflicts with principles and ADRs

None. P5: the inline role check in `project.get`,
`auth.roleStringToProjectRole`, two `requireSystemAdmin` copies, the MCP
handler's redundant viewer floor, and (frontend) `useCanAdminProject` and
the hand-written admin checks are deleted with their replacements.

## Alternatives

- A server-sent capability set per project: computed from the same
  per-operation table, so the server still owns the table and the UI still
  needs a key per action, plus a new endpoint and per-request work.
- A hand-written TS role map: two tables (Go guards, TS map) kept equal only
  by a test; the spec is already the place both sides are tested against.
- A remembered landing project in localStorage: per-user client state and a
  stale-id case, for little gain before usability tasks show friction.

## Test plan

- `TestProjectRoutesEnforceDeclaredRole` (`internal/execplane`): every
  project route declares a role, and every declared operation is
  registered; one below → 403, at the role → neither 403/401 nor 5xx.
- `TestProjectRoleStringRoundTrips`, `TestMemberHandlerRejectsUnknownRole`,
  `TestProjectListIsFilteredOrderedAndCarriesRole`,
  `TestProjectGetCarriesRoleAndAnswersNotFoundFirst`.
- `test/project-roles.test.ts`: the generated role table is current.
  `test/role-gates.test.ts`: create/edit routes declare `requires`, gated
  components call `useCan`. `e2e-auth/project-viewer.spec.ts` (built-in
  auth): same-tab admin → viewer → member, no write controls for a viewer,
  member actions without admin ones, role and no-access notices; in one
  tab with sidebar navigation, a demotion, a removal and a project deletion
  show at the next refused call, and a non-admin gets the system notice.
  `e2e/notebook-open.spec.ts`: the list and panel open the same proxy URL.
- Adversarial QA: viewer on every mutating route, same-tab identity
  switches, member removed while signed in, project deleted while selected,
  Home + remote Member.

## Rollout notes

No migration or config change. `Project.role` is a new required response
field; the UI is the only client in the repo.
