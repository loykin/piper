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

1. The list route renders `DataBodyTemplate` with a `ResourceList`.
2. The primary create action is placed in `ResourceList`'s `toolbarRight` and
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
9. `ResourceList` shows a failed list query. Elsewhere, surface it with `shared/components/QueryErrorNotice.tsx`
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

11. A list page is `useListState()` and `ResourceList`:
    ```tsx
    const list = useListState()
    const query = useThings(list.query)

    <ResourceList
      list={list}
      query={query}
      columns={columns}
      sorts={['name', 'updated_at']}
      noun="things"
      onRowClick={row => open(<ThingDetailPanel id={row.id} />)}
    />
    ```
    `useListState` keeps the page and its size, the search and the sort in the URL, and
    `list.setFilter`/`list.filter` other filters. `ResourceList` has the search
    box, the grid, the pager, the error notice and the empty text. The server
    searches, sorts and filters all rows; a page never filters or sorts the rows
    it was given. Only a list that is whole on the page (sweep trials, agent
    tokens) uses `useTextFilter`.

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
| Detail panel data | The panel receives the resource **id** (or name) and reads it through a query — never the row object. The row is a snapshot; a panel holding it shows stale state after any action and computes the next action from old values. A new resource gets a route for one item. Immutable history entries are the only exception. | `PanelPlaceholder` for loading / gone |
| After an action in a panel | The panel stays open and refreshes itself. It closes only when the resource is gone (delete, which moves a service to history, and purge) — the page closes it in the confirm handler after success, not before the dialog opens. | `useSidePanel().close()` in `onConfirm` |
| Loading / missing / failed | Panels render `PanelPlaceholder query={…}`, pages `PageState query={…}`. Only a 404 says "Not Found"; any other error says "Failed to Load" with Retry, so a server error never reads as "deleted". | `shared/queryState.ts` `resourceState` |
| Status colors | Every backend status string (including storage's `unavailable` → danger) maps to a tone in `shared/status.ts`, the only status→color map; an unlisted one renders neutral grey, so `status.test.ts` lists the backend's statuses and fails on a gap. Settings pages (including System › Settings, one group for each section it gets) show status with `StatusBadge` and load errors with `QueryErrorNotice`, like list pages. | `StatusBadge`, `QueryErrorNotice` |
| Panel chrome | The link into a running service or notebook shows its word, **Open**. The other actions are `IconButton`s, then the shared close button. | `PanelCloseButton` |
| Choosing from a list | A choice among rows that grow with the project (a run, a template version, a volume, a credential, a person) searches the server as you type; a short fixed list is a `Select`. A form reads the chosen item by its id, not from the page of choices. | `shared/components/ResourcePicker` |
| Select labels | When an option's label differs from its value (`admin` → "Admin"), pass the options as the Select's `items` too — Base UI's trigger otherwise shows the raw value after a choice. Shared option lists live with their type (`PROJECT_ROLE_ITEMS`). | — |
| Popups inside a panel | `@loykin/side-panel` closes on any click outside the panel element, and popups render in a portal outside it. Dialogs are exempt through the `data-state="open"` marker our `DialogContent`/`AlertDialogContent` add; wrap a `Select`/`DropdownMenu`/`Popover`'s content in `PanelGuard`, or choosing an option closes the panel. | `PanelGuard` from `@loykin/side-panel` — a workaround until the library itself ignores clicks inside portaled popups |
| Copy style | Labels, buttons, titles, panel eyebrows, and pending labels ("Signing In…") are Title Case, and an ellipsis is the single character "…" ("Cron Expression", "Deploy to Schedule"); descriptions, help text, messages, and questions are sentence case. Identifiers (`access_key_id`) and acronyms stay as written. | `lib/copy.ts` `titleCase`; `test/copy.test.ts` checks `label`/`title`/`submitLabel`/`eyebrow` attributes and inline text of `Button`, `Label`, dialog titles and headings — other strings (sidebar items, Select items, table headers) are not checked |
| Empty list | "No {plural} yet.", or "No {plural} match." with a search. The create button is already in the toolbar, so no call to action; pass `empty` only for a hint the user can't infer. | `ResourceList` |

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
    // The page, search and sort in the address are those of the tab that is left.
    setSearchParams({ tab: next }, { replace: true })
  }

  <DataBodyTemplate activeTab={activeTab} onTabChange={handleTabChange} ...>
    <DataBodyTemplate.Tab id="config" label="Configuration">...</DataBodyTemplate.Tab>
    <DataBodyTemplate.Tab id="objects" label="Objects">...</DataBodyTemplate.Tab>
  </DataBodyTemplate>
  ```
- **A tab whose content is a list/grid still follows the Resource List
  Interaction Pattern above** — render `ResourceList` as that tab's direct child, exactly as it would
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

- `shared/components/HistoryTab.tsx` — a `ResourceList` with row → panel. It takes
  the owner's list hook (`useEntries(query)`), its columns, `renderPanel` and a noun.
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

### Reading a list

- API layer: `listX(projectId, query: ListQuery)` returns
  `projectApi(projectId).getPaged<T>(path, query)` (or `api.getPaged` for a
  system-scoped list), a `Paged<T>` (`{ items, total }`, from `lib/api.ts`). Never
  invent a per-feature envelope key. A list with filters of its own extends
  `ListQuery` with their names in the API.
- Hook layer: one `useX(query)` with the query in its key and
  `placeholderData: prev => prev`, so the grid doesn't flash empty between pages.
- There is no hook that reads everything. Ask for what is needed instead: one
  item by its id, the names of a page's people (`useActorNames(ids)`), whether
  there is any (`{ limit: 1 }` and `total`), a chooser (`ResourcePicker`). The
  page of an experiment, which compares all runs, reads pages of `MAX_ROWS` up to
  a limit and says what it left out.
- `sorts` are the sort names of the server for this list
  (`store/listsql/lists.go`); a column's id is the field's name, and the other
  headers are not clickable.
- Lists bounded by their parent use `getList<T>(...)`, cursor lists
  `getCursorList<T>(...)`. All three throw `ContractError` when the body isn't a
  JSON array (or the total header is missing) — don't wrap them in
  `Array.isArray(data) ? data : []`. The backend's side of the contract is
  enforced by `list_contract_test.go`.

A child list inside a detail view that needs the full set anyway (a run's steps in
`features/runs/components/StepList.tsx`) may page on the client with
`DataGridPaginationCompact`. One that grows is paged by the server with a
`DataGrid` and `DataGridPaginationBar`, its page in `useState`: a schedule's runs, a
template's versions.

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
