# One way to list

> Status: Implemented

## Problem

Every list page was paged by the server, but each list was built by itself, and they
differed in what a user noticed:

- **Search looks at one page only.** Twelve pages filter the rows they were given:
  Templates, Runs, Schedules, Services, TensorBoard, Notebooks, Notebook Volumes,
  Credentials (its kind too), Alert Rules, Project Members, Users and Federation Members.
  A row on another page is not found, and nothing says so. Only Experiments and the
  history tabs search on the server.
- **Sorting does too.** GridKit sorts by a header click unless told not to, and no page
  tells it, so the click orders the page shown.
- **Without `limit` a list answers everything, except templates, which stop at 50**
  (`pipelineRepo.List`) and send no count. New Sweep and Schedules ask without one: from
  the 51st version on, an older version cannot be chosen, and its schedule shows no template.
- **Pages are not exact.** Most lists order by `created_at` or `queued_at` alone, so rows
  with the same time may repeat on or be missing from the next page.
- **`name` means two things**: exact for templates, contained in for experiments and
  histories. A wrong `limit` is refused by experiments and ignored elsewhere.
- **The page of templates counts wrong.** It pages by version and groups what it got, so
  a template split over two pages shows two wrong version counts.
- **Pages load whole lists to look up one thing**: names of schedules, templates and
  people, the choices of a form, and one volume, member or user for its panel. The deploy
  form loads every successful run. The page of an experiment loads its runs and sends one
  metric request per run.
- **Rows are heavy.** Runs, schedules, templates, services, notebooks and TensorBoards
  carry their YAML in lists. On the demo 57 runs are 135 KB.

The same `LIMIT`, `COUNT` and `WHERE` code is written in every repository, once for each
database.

## Non-goals

- A general filter language, or filters over any column.
- Cursors for these lists. The pages show page numbers and a total. Metrics and logs keep
  their cursors.
- An envelope around the rows: a list stays a JSON array with `X-Total-Count`.
- Full-text search, or search inside YAML and logs.
- Lists bounded by their parent: a run's steps and artifacts, a user's memberships, one
  holder's agent tokens. The list of projects too, which the project switcher needs whole.

## Design

### The contract

Every list that can grow takes the same query:

| Parameter | Rule |
|---|---|
| `limit` | 1 to 200, 50 when left out |
| `offset` | 0 or more |
| `search` | contained in the list's searched columns, any case, `%` and `_` taken literally |
| `sort` | one of the list's sort names, `-` in front for descending |
| a field's name | exactly that value: `status`, `experiment`, `pipeline_name`, `kind`, `name` |

Anything else in `limit`, `offset` or `sort` is 400. `X-Total-Count` is always sent and
counts what matches. No request answers everything: a client reads on by `offset`. The
order always ends with the row's key, so pages neither repeat nor skip rows.

### On the server

- `internal/listing` is neutral: `Query` (limit, offset, search, sort) and `Page[T]`
  (items, total). `httpx.ListQuery(c)` reads it and `httpx.WriteList` answers it. No
  handler reads or answers these itself.
- A repository has `List(ctx, projectID, filter) (listing.Page[T], error)`; the filter has
  the resource's exact fields and a `Query`. `Count` goes: the total comes with the page.
- What the server itself needs whole (project deletion, recovery, "which services use this
  run") asks the same method with a zero `Query`, which is the whole list. Only the edges
  set a limit: HTTP 50, and MCP its own.
- `internal/store/listsql` builds the statement of a list once for both databases. Each
  list declares its table, searched columns, sort names and key in `lists.go`; an unknown
  sort name is refused there, so the declaration is the only list of them.
- Uploads and files come from the object store, not a table. They give their entries to
  `listing.Slice`, which applies the same query in memory. Files have no sort: folders
  come first.
- MCP list tools pass the same `Query` and keep their own smaller limits.

| List | Searched | Default order |
|---|---|---|
| runs | name, pipeline, id | `-started_at` |
| experiments | name | `-latest` |
| pipeline-templates | name, description | `-created_at` |
| schedules, services, tensorboards, notebooks, alert-rules | name | `-created_at` |
| notebook-volumes | label, id | `-created_at` |
| credentials, mlflow-integrations | name | `name` |
| service and notebook history | name | `-stopped_at` |
| notebook-executions | notebook, path | newest first |
| run-requests | template, experiment | newest first |
| members, candidates, users | username | as today |
| federation audit events | type, member, project | newest first |
| federation members | id | as today |
| uploads, files | name | `name` |

Ranking runs by a metric (`metric_step`, `metric_key`) stays as it is: the metric store may
be another system, so it cannot be part of the statement.

### What the pages no longer load whole

- **Rows are light**: no list carries YAML, except the histories, whose entries have no
  detail; the detail answers it. The panels that show the YAML of the clicked row read
  it. `step_inputs` and `metric_definitions` stay in a run's row.
- **A row names what it points to**: a run its schedule, a schedule its template and
  version. Both are in the execution database, so it is a join. People are in the control
  database: `GET /members?user_id=` and `/users?id=` take several ids.
- **One item has a route**: `GET /notebook-volumes/{id}`, `/members/{user_id}` and
  `/api/system/users/{id}`.
- **A template is a row**: `GET /pipeline-templates?latest=true` answers the newest version
  of each name with the number of versions, and `name=` its versions. The page pages by
  template. The detail of a version an agent saved names the last one of a person
  (`person_version_id`), so the comparison needs no list.
- **An experiment asks once for its metrics**: `GET /runs/metrics/latest?experiment=` answers
  the latest values of the runs of a page of `GET /runs` with the same query, and its
  count counts runs. Comparison needs them all, so the page reads the runs in
  pages of 200 up to 1000 and says when there are more.
- **The deploy form** gets the pipelines that have a successful run from
  `GET /runs/pipelines?status=success`, and then the runs of the chosen one.

### On the page

- `useListState()` keeps the page and its size, search and sort in the URL, waits for a
  pause in typing and goes back to the first page when the search or the sort changes. A
  link or Back shows the same list.
- `ResourceList` in `shared/components` joins that state to the search box, the grid and
  its footer, as `HistoryTab` does for histories today. A page gives it a query, its columns
  and a noun. `useTextFilter` stays only for lists that are whole on the page.
- A header sorts only if its column names a sort of the server. The others are not
  clickable.
- `ResourcePicker` is a chooser that searches on the server, for templates, runs, volumes,
  credentials, uploads and people, built on Base UI's Combobox; no kit changes.

## Tree nodes changed

- [store](../architecture/components.md#store): one builder of list statements.
- [contract-rest](../architecture/components.md#contract-rest) and
  [api-conventions](../playbooks/backend/api-conventions.md): the contract above.
- [ui](../architecture/components.md#ui) and
  [resource-pages](../playbooks/frontend/resource-pages.md): rule 11 and "Pagination" are
  replaced by the two shared parts.
- Every component with a list keeps its data; only how it is read changes.

## State: new or changed owners

No new state. One index: `runs(project_id, experiment)`. Templates have a unique key on
project, name and version already.

## Interfaces changed

contract-rest, for every list: the query, the limit when none is given, the count always
sent. `name` of experiments and histories becomes `search`. The YAML leaves the rows.
`GET /schedules/{id}/runs` goes, as `GET /runs?schedule_id=` answers the same. New routes as
above. contract-mcp: `search` in the list tools; `name` of the
templates and `status` of the volumes are exact.

## Interactions with existing features

- Project scoping: every list of a project adds it as a condition (`listsql.InProject`). `TestProjectBoundaryContract` covers the new routes.
- Deletion, recovery and retention: read the whole list as before.
- Auth: the roles of the routes stay. The new ones are for viewers, users for system admins.
- Storage backend: uploads and files list from the store, as today.
- Remote Member: the Home relays the query and the count. A Member of an older version
  ignores `search` and `sort`, so both are updated together.

## Conflicts with principles and ADRs

None. It removes a copy per list (P5), and
[ADR 0008](../decisions/0008-no-pre-release-compatibility.md) lets the old forms go.

## Alternatives

- **Search on the server page by page, each in its own way**: less at once, and the
  lists still differ.
- **Load everything and filter on the page**: search is then right, but every page grows
  with the project, and lists are asked again on every event.
- **Cursors**: steady under inserts and fast at any depth, but no page numbers. Offset is
  fast enough: with 100,000 runs in SQLite the first page takes 0.1 ms, a search with its
  count 46 ms and the last page 116 ms.
- **A backend query of GridKit** (`queryMode`): ties the contract to a kit, and history
  tabs, choosers and MCP need it too.

## Test plan

- One suite in `repotest` that every list runs on both databases: page, count, search with
  `%`, `_` and capitals, each sort name, equal times over a page edge, another project.
- A contract test over the spec: every array answer either takes the four parameters and
  sends the count, or is named as bounded by its parent.
- In a browser, on one page of each kind: a row of page 3 is found; a sort orders over
  pages; Back keeps the search. A project with 60 template versions offers and names all.
- 100,000 runs in SQLite: first page and search under 100 ms. PostgreSQL is not measured.

## Rollout notes

The migration adds the index. Clients of the API that ask without `limit` get 50 rows
and must follow the count.
