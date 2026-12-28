# Resource Pages

> Read this when: building or changing a list page, detail panel, tabbed page, or confirm dialog.
> Parent: [components.md#ui](../../architecture/components.md#ui)

## Page conventions

- Pages are thin: fetch via hooks, compose with DesignKit template + DataGrid.
- No business logic in pages — keep it in `features/<domain>/`.
- Each page is lazy-loaded in `App.tsx` (see Route Loading — `lazyRouteComponent`).
- A list page has one sidebar entry in `nav.ts`, in the group that names what
  it holds ([routing](routing.md#sidebar)); its crumbs start with that group.
- **Use `DataBodyTemplate`** for data/list/settings pages (see the DesignKit consumer guide loaded by the [frontend index](README.md)).

## Resource List Interaction Pattern

Resource management pages must use the same interaction model unless a
documented domain constraint requires an exception:

1. The list route renders `DataBodyTemplate` with a `DataGrid`.
2. The primary create action is placed in `DataBodyTemplate.Resource`'s
   `toolbarRight` (the DesignKit managed-table contract) and
   navigates to a dedicated route such as `/users/new` or
   `/projects/:project_id/credentials/new`.
3. Do not place a create/edit form permanently above the list.
4. Do not put a create/edit form in a `Dialog`, `AlertDialog`, or SidePanel.
5. Clicking a data row opens a detail SidePanel using
   `SidePanelProvider`, `useSidePanel()`, and DesignKit `PanelTemplate`.
6. Detail panels belong in `features/<domain>/components/`, not inline in the
   page. They may show metadata and quick actions but are not full create/edit
   pages.
7. Set `rowCursor` when `onRowClick` is present. Interactive controls inside a
   row must call `event.stopPropagation()` so they do not also open the detail
   panel.
8. Confirm with `shared/components/ConfirmDialog` — never assemble
   `AlertDialog` parts or call `confirm` (both are lint errors; browser
   dialogs `alert`/`confirm`/`prompt` are rejected whether called bare or
   through `window.`, `globalThis.` or `self.`). See
   [Resource UI Rules](#resource-ui-rules) below for which actions confirm and how the copy reads.
   Back the pending target with `shared/hooks/useDeleteTarget.ts` (one target)
   or `useConfirmAction.ts` (several verbs on one view) instead of a
   hand-rolled `useState`. When the same confirmation appears on a list page,
   a panel, and a detail page, give it one per-domain component
   (`features/schedules/components/DeleteScheduleDialog.tsx`) that owns the
   mutation and takes an `onDeleted` callback.
9. Surface a failed list query with `shared/components/QueryErrorNotice.tsx`
   in `DataBodyTemplate.Resource`'s `notice` prop — `message`, `error`, and
   `onRetry={() => void query.refetch()}`. Don't hand-roll an error `<p>`;
   every list page's query can fail and the retry affordance is part of the
   contract, not an optional extra.
   **The `notice` prop itself must evaluate to a falsy value (not an empty
   `<>...</>` Fragment) when there is nothing to show.** `Resource` renders a
   spacer container whenever `notice` is truthy, even if that Fragment's own
   children are all `false` — an empty Fragment is still a truthy React
   element. Passing `notice={cond && <X/>}` for a single condition is safe;
   for two conditions, gate the whole Fragment on their combined truthiness
   instead of just wrapping both in a bare Fragment:
   ```tsx
   // ✗ wrong — <>...</> is truthy even when both children render false,
   // so Resource reserves ~12px of empty space below the toolbar on every
   // page load, not just when there's actually a notice to show
   notice={
     <>
       {query.isError && <QueryErrorNotice ... />}
       <MutationErrors of={[toggle, rerun]} />
     </>
   }

   // ✓ correct — notice is false outright when neither condition applies
   notice={(query.isError || hasMutationError([toggle, rerun])) && (
     <>
       {query.isError && <QueryErrorNotice ... />}
       <MutationErrors of={[toggle, rerun]} />
     </>
   )}
   ```
10. Row action columns render icon-only controls — `RowActions` wrapping
    `IconButton`s (the `label` prop supplies a11y text and a tooltip, never
    visible text). Never render an action as a `Button`/anchor with both an
    icon and visible text sitting next to icon-only siblings — pick one style
    for the whole row and it's icon-only. This also applies to a link-style
    action (e.g. an external "Open" link): style it as an icon-only anchor at
    the same `size-7`/`icon-sm` dimensions, not a full labeled button.

11. Every list page's `toolbarLeft` opens with a text search box built from
    `@loykin/filter-input`'s `FilterInput` (`type: 'text'`), not a raw
    `<Input>`. Wrap it in a fixed-width `<div>` (`w-48`/`w-52`) since it
    fills its container:
    ```tsx
    const [nameFilter, setNameFilter] = useState('')
    const filtered = useTextFilter(query.data?.items, nameFilter, item => item.name)

    <DataBodyTemplate.Resource
      toolbarLeft={
        <div className="w-48">
          <FilterInput
            config={{ key: 'itemSearch', type: 'text', placeholder: 'Search items…' }}
            value={nameFilter}
            onChange={v => setNameFilter(typeof v === 'string' ? v : '')}
          />
        </div>
      }
    >
    ```
    Where the list endpoint supports a server-side name filter (Experiments'
    `name`, the Templates list, both History tabs' `name`), pass the filter to
    the query instead and reset to the first page when it changes.
    Otherwise `useTextFilter` filters only the current page — the same
    accepted trade-off as `CredentialsPage`'s `kind` filter. Pass `useTextFilter` the query's own array
    (`query.data?.items`), not a `?? []`-derived local — the latter is a fresh
    array every render and defeats memoization.
    `FilterInput`'s own `inputClassName`/`classNames.control` cannot reliably
    override the package's base `.fi-control` styles (padding, height, etc.)
    because the package's stylesheet wins the CSS import order (a known
    `@loykin/filter-input` issue). Don't fight this with utility class
    overrides.

## Resource UI Rules

The same action looks and behaves the same on every resource page. Each rule
is carried by a shared component, so following it is the default:

| Concern | Rule | Carried by |
|---|---|---|
| Create button | `toolbarRight`, "+ New {Noun}" (e.g. "New Rule"). A resource that is started rather than just created uses its verb: "Deploy Service", "Launch Notebook". | `shared/components/CreateButton` |
| Which actions confirm | Irreversible or interrupting actions confirm: Delete, Remove, Stop, Cancel, Purge, Revoke. Reversible ones run immediately: Enable/Disable, Start, Restart, Retry, Rerun, Approve/Deny. | `ConfirmVerb` (`lib/copy.ts`), used by `ConfirmDialog` |
| Confirm copy | Title "{Verb} this {noun}?", button "{Verb} {noun}" → "{Verbing}…" while pending, Cancel button ("Back" for the verb Cancel). The description names the specific target. | `ConfirmDialog` (`verb`, `noun`, `description`) |
| Failed confirmed action | The dialog stays open and shows the error (`error` prop). Never close it before the mutation settles. | `useDeleteTarget` / `useConfirmAction` `.confirm()` |
| Failed unconfirmed action | Shown in the page `notice` or at the top of the panel — never swallowed, never `alert()`. Empty `catch {}` and browser dialogs (`alert`, `confirm`, `prompt`, bare or via `window.`/`globalThis.`/`self.`) are lint errors. | `shared/components/MutationErrors` |
| Detail panel data | The panel receives the resource **id** (or name) and reads it through a query — never the row object. The row is a snapshot; a panel holding it shows stale state after any action and computes the next action from old values. Without a single-item endpoint, find the item in the full-list hook (`useMembers`, `useUsers`, `useNotebookVolumes`). Immutable history entries are the only exception. | `PanelPlaceholder` for loading / gone |
| After an action in a panel | The panel stays open and refreshes itself. It closes only when the resource is gone (delete, which moves a service to history, and purge) — the page closes it in the confirm handler after success, not before the dialog opens. | `useSidePanel().close()` in `onConfirm` |
| Loading / missing / failed | Panels render `PanelPlaceholder query={…}`, pages `PageState query={…}`. Only a 404 says "Not Found"; any other error says "Failed to Load" with Retry, so a server error never reads as "deleted". | `shared/queryState.ts` `resourceState` |
| Status colors | Every backend status string (including storage's `unavailable` → danger) maps to a tone in `shared/status.ts`, the only status→color map; an unlisted one renders neutral grey, so `status.test.ts` lists the backend's statuses and fails on a gap. Settings pages (including Backends, one `BackendSection` per backend) show status with `StatusBadge` and load errors with `QueryErrorNotice`, like list pages. | `StatusBadge`, `QueryErrorNotice` |
| Panel chrome | The link into a running service or notebook shows its word, **Open**. The other actions are `IconButton`s, then the shared close button. | `PanelCloseButton` |
| Select labels | When an option's label differs from its value (`admin` → "Admin"), pass the options as the Select's `items` too — Base UI's trigger otherwise shows the raw value after a choice. Shared option lists live with their type (`PROJECT_ROLE_ITEMS`). | — |
| Popups inside a panel | `@loykin/side-panel` closes on any click outside the panel element, and popups render in a portal outside it. Dialogs are exempt through the `data-state="open"` marker our `DialogContent`/`AlertDialogContent` add; wrap a `Select`/`DropdownMenu`/`Popover`'s content in `PanelGuard`, or choosing an option closes the panel. | `PanelGuard` from `@loykin/side-panel` — a workaround until the library itself ignores clicks inside portaled popups |
| Copy style | Labels, buttons, titles, panel eyebrows, and pending labels ("Signing In…") are Title Case, and an ellipsis is the single character "…" ("Cron Expression", "Deploy to Schedule"); descriptions, help text, messages, and questions are sentence case. Identifiers (`access_key_id`) and acronyms stay as written. | `lib/copy.ts` `titleCase`; `test/copy.test.ts` checks `label`/`title`/`submitLabel`/`eyebrow` attributes and inline text of `Button`, `Label`, dialog titles and headings — other strings (sidebar items, Select items, table headers) are not checked |
| Empty list | `emptyMessage` "No {plural} yet." The create button is already in the toolbar, so no call to action; use `emptyContent` only for a hint the user can't infer. | — |

Rule 5 has no standing exception for "the row only has a few columns" or
"there's nothing more to show than the grid already displays" — a column
that's truncated or `flex: 1`-squeezed off-screen (an object key, a long ID)
is exactly the case a detail panel exists to fix, and even a read-only
resource (no create/edit form) still benefits from one for that reason. Before
skipping rule 5, check whether the omission is because there's truly nothing
to show, or because the page just didn't get a panel built yet.

Reference implementations:

- List + SidePanel: `pages/pipelines/PipelinesListPage.tsx`,
  `pages/notebooks/NotebooksPage.tsx`, `pages/system/UsersPage.tsx`,
  `pages/credentials/CredentialsPage.tsx`, `pages/notebooks/NotebookVolumesPage.tsx`,
  `pages/serving/ModelsPage.tsx` (built from
  `features/uploads/components/UploadsSection.tsx`)
- Dedicated create page: `pages/credentials/CredentialCreatePage.tsx`,
  `pages/system/UserCreatePage.tsx`
- Detail panel: `features/pipelines/components/PipelineDetailPanel.tsx`,
  `features/access/components/UserDetailPanel.tsx`,
  `features/credentials/components/CredentialDetailPanel.tsx`,
  `features/uploads/components/UploadDetailPanel.tsx` (read-only file list)

- File browser: `pages/data/FilesPage.tsx`. A folder is not a resource with a
  detail panel: clicking one opens it (its path is in the URL, one crumb per
  level) and clicking a file previews it. Upload puts files into the open folder. Rows are selected with the grid's
  `checkboxConfig` and deleted together through one `ConfirmDialog`.

## One-time secrets

A create response that carries a secret shown once (an agent token) is
shown on the create page itself, in place of the form: the secret with a
`shared/components/CopyBlock`, what to do with it, and a Done button back
to the list. The secret lives only in that page's state — never in a URL, a
query key or browser storage — and its mutation hook sets `gcTime: 0`, so
leaving the page drops it from the mutation cache too
(`pages/agents/AgentTokenCreatePage.tsx`, `features/agent-tokens/hooks.ts`).
The list and panel show only the non-secret prefix.

## Tabs (`DataBodyTemplate.Tab`)

A page with multiple independent resource areas uses `DataBodyTemplate.Tab`,
one per area, as direct children of the `DataBodyTemplate` root — never
nested inside `Body`, `Group`, or another layout mode. Notebooks (Servers |
History) and Serving (Services | History) are the reference; each tab's
content is its own component that calls its own query hooks.

- **Bind the active tab to a URL search param**, not bare `useState`. Left
  uncontrolled, `DataBodyTemplate` defaults to internal state that resets to
  the first tab on every reload — a real regression a user will hit by
  refreshing the page.
  ```tsx
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? DEFAULT_TAB

  function handleTabChange(next: string) {
    setSearchParams({ ...Object.fromEntries(searchParams), tab: next }, { replace: true })
  }

  <DataBodyTemplate activeTab={activeTab} onTabChange={handleTabChange} ...>
    <DataBodyTemplate.Tab id="config" label="Configuration">...</DataBodyTemplate.Tab>
    <DataBodyTemplate.Tab id="objects" label="Objects">...</DataBodyTemplate.Tab>
  </DataBodyTemplate>
  ```
- **A tab whose content is a list/grid still follows the Resource List
  Interaction Pattern above** — render `DataBodyTemplate.Resource` (toolbar,
  `notice`, pagination footer) as that tab's direct child, exactly as it would
  appear under `Body` on a non-tabbed list page. Do not substitute
  `DataBodyTemplate.Group` for a tab's list content — `Group` is for
  form-workflow save boundaries ([forms](forms.md)), and using it for a
  list silently drops the managed-table toolbar/notice/pagination contract
  the other list pages follow, producing a table with a different structure
  than every other list in the app.
- A tab whose content is a settings form still follows [forms](forms.md)
  (`DataBodyTemplate.Group layout="stacked"`).

## History tabs

"History" means the past instances of a long-running workload (a notebook
server's runs, a service's deployments), not a resource's own list — the run
list is **Runs**. A history is a `History` tab on its owner's page
(`?tab=history`), never a nav item or a route of its own, and is built from
the shared pieces only:

- `shared/components/HistoryTab.tsx` — paging, the server-side name filter,
  the grid, the error notice and row → panel. It takes the owner's paged hook
  (`useEntries(name, limit, offset)`), its columns, `renderPanel` and a noun.
- `shared/history.tsx` — `HistoryEntry` (the spec's `HistoryEntry` schema;
  a feature history type `extends` it) and `historyColumns(nameHeader,
  specific)`: Name, Final Status, the workload's own columns, Started, Ended,
  Duration, in that order on every tab.
- `shared/components/HistoryPanel.tsx` — eyebrow "History", the reason, the
  common rows and the spec; the feature's panel passes only its own rows.
  Entries are immutable, so the panel shows the row it was opened with.

Durations are formatted by `fmtDuration` in `lib/format.ts` only; ESLint
rejects a local function named `…elapsed`/`…duration` anywhere else.

## DataGrid (list pages)

```ts
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
```

Column definitions live in `features/<domain>/columns.tsx`.
Columns passed to `<DataGrid>` should be memoized with `useMemo` when they capture callbacks.

### Pagination

Every list page uses **server-side pagination with `DataGridPaginationBar`** —
this is the DesignKit `managed-table` contract's only sanctioned pagination
component; `DataGridPaginationCompact` client-side paging is not an
alternative, even for small collections. One exception: a bounded child list
inside a detail view, where the view already needs the full set (a run's
steps in `features/runs/components/StepList.tsx`), may page on the client
with `DataGridPaginationCompact`. Anything that grows over time pages on the
server — a schedule's runs on the schedule detail page and panel use
`useRunsPaged`. Agent tokens are the other exception: the endpoint returns a
holder's (or, for a project admin, the project's) tokens in full, so the
Connect tab's grid has no pagination. `pages/pipelines/RunsPage.tsx` /
`features/runs/{api,hooks}.ts` (`useRunsPaged`) is the reference
implementation — copy its shape for a new list page:

- API layer: a `listXPaged(projectId, limit, offset)` function that returns
  `projectApi(projectId).getPaged<T>(...)` (or `api.getPaged` for
  system-scoped lists) — a `Paged<T>` (`{ items, total }`, from `lib/api.ts`).
  Never invent a per-feature envelope key (`{ users }`, `{ rules }`, …); every
  paged list is `Paged<T>` and pages read `query.data?.items`. `total` comes
  from the `X-Total-Count` response header, which the server only sets when a
  `limit` query param was sent — see `internal/httpx.SetTotalCountHeader` on
  the Go side — so a paged call must always send `limit`.
- Unpaginated lists use `getList<T>(...)`, cursor lists `getCursorList<T>(...)`.
  All three throw `ContractError` when the body isn't a JSON array (or the
  total header is missing) — don't wrap them in `Array.isArray(data) ? data :
  []`. That guard turned a backend regression into a silently empty list; the
  backend's side of the contract (never `null`) is enforced by
  `list_contract_test.go`.
- Hook layer: a `useXPaged(limit, offset)` query with
  `placeholderData: (prev) => prev` so the grid doesn't flash empty between
  pages.
- Page layer:
  ```tsx
  const [pageIndex, setPageIndex] = useState(0)
  const query = useXPaged(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const total = query.data?.total ?? 0

  <DataGrid
    classNames={{ footer: 'pt-3' }}
    pagination={{
      pageSize: PAGE_SIZE,
      pageIndex,
      pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)),
      onPageChange: setPageIndex,
    }}
    footer={(table) => <DataGridPaginationBar table={table} totalCount={total} />}
  />
  ```

Keep the existing unbounded `useX()`/`listX()` hook and API function too when
other call sites need the full, un-paginated list (e.g. populating a lookup
map or a picker dropdown) — don't force those callers through the paginated
variant. Add `Offset`/`Count` to the Go repository interface and both SQLite
and Postgres implementations (see `internal/pipeline/run` for the reference
shape); don't add pagination to only one store backend.

## Users and Project Members

- A User is a system identity. Its built-in login identifier is `username`;
  do not invent profile fields that the backend cannot persist.
- `system_admin` is the only global privilege. It grants system administration
  and implicit access to every project.
- `viewer`, `member`, and `admin` are project-specific roles stored on Project
  Memberships, not on User accounts.
- The Users detail SidePanel must show the account's project memberships so
  global and project access are visibly connected.
- The Project Members page manages memberships for the current project.
  Add members by exact username; never require users to copy an opaque user ID.

## Role-aware actions

The server enforces every role; the UI only stops offering what it would
refuse. Never restate a role by hand.

- Ask `const can = useCan()` (`features/projects/access.ts`) with the
  operation the control performs: `can('POST /schedules')`,
  `can('ANY /notebooks/{name}/proxy/{path}')`. The key is the method and
  path below the project in `src/lib/projectRoles.gen.ts`, generated from
  openapi.yaml; a removed or misspelled operation fails `tsc`. Pass `can`
  into column factories rather than a boolean per action.
- Hide an action the role does not allow (New, Run, Deploy, Stop, Delete,
  Edit, Rotate, Add, …): don't render it. Render a control that also shows a
  value (a member's role, the execution policy) disabled instead, so the
  value stays readable.
- Ownership rules stay as the server keeps them:
  `can(op) && (role === 'admin' || own)` for an execution cancel.
- A create/edit route declares `staticData: { requires: '<operation>' }`
  in `App.tsx`; `ProjectLayout` shows "Role Required" instead of the form
  (see [routing](routing.md#routing)). When every page under a sidebar item is
  for one role (Files), the item declares `requires` in `nav.ts` instead: the
  sidebar hides it and `ProjectLayout` applies it to its pages.
- The role is cached; a refused call refetches it
  ([data-and-api](data-and-api.md#stale-access)), so a page needs no check
  of its own for a role that changed while it was open.
- System pages sit under `SystemLayout` (see [routing](routing.md#routing));
  system actions (users, project create/delete, Members of
  the Home) check `useIsSystemAdmin()` from `features/auth/context.tsx`,
  the only reader of `system_admin` and `capabilities.authentication`
  outside the Users screens that display the flag.
- `test/role-gates.test.ts` checks these by reading the source;
  `e2e-auth/project-viewer.spec.ts` checks the behavior.
