@../../../../designkit/docs/consumer-guide.md

---

# Frontend Playbooks

> Parent: [components.md#ui](../../architecture/components.md#ui)

Rules for `frontend/`, one file per area. The DesignKit consumer guide above is
loaded first; these playbooks add Piper-specific rules on top of it.

| Playbook | Read this when |
|---|---|
| [data-and-api](data-and-api.md) | Fetching data, adding a feature `api.ts`/`hooks.ts`, query keys, or touching `openapi.gen.ts` |
| [routing](routing.md) | Adding or renaming a route, breadcrumbs, or lazy loading |
| [ui-and-styling](ui-and-styling.md) | Writing any JSX, choosing colors, or importing CSS |
| [resource-pages](resource-pages.md) | Building or changing a list page, detail panel, tabbed page, or confirm dialog |
| [forms](forms.md) | Building a create/edit form or a submitting dialog |
| [polling](polling.md) | A hook uses `refetchInterval` or a page shows live status |
| [testing](testing.md) | Adding tests or deciding which suites to run |

Before signing off, follow the [adversarial QA playbook](../qa/adversarial-qa.md).

## Stack

- React 19, TypeScript, Vite
- Tailwind CSS v4, `@loykin/designkit`, `@loykin/gridkit`
- React Query (`@tanstack/react-query`) for all server state
- TanStack Router (`@tanstack/react-router`)
- React Hook Form + Zod for validated forms

## Directory Layout

```
frontend/src/
  App.tsx                  — router, sidebar, auth gate
  nav.ts                   — sidebar groups and items (pure data; nav.test.ts)
  main.tsx                 — entry point
  openapi.contract.ts      — tsc check that feature types match the spec (see data-and-api)
  lib/
    api.ts                 — HTTP clients: api (system), projectApi (project-scoped)
    openapi.gen.ts         — generated from docs/reference/openapi.yaml (never edit)
    query.ts               — polling helpers (backgroundPolling, …)
    router.tsx             — the only navigation API for pages and features
    copy.ts                — UI copy helpers (titleCase, createCopy, verbs)
    utils.ts               — cn()
    format.ts              — fmtDate/fmtTime/fmtDay/fmtDuration/fmtBytes/errorMessage (never hand-roll these)
  features/
    <domain>/
      api.ts               — raw fetch functions (no React)
      hooks.ts             — React Query hooks (useQuery / useMutation)
      types.ts             — TypeScript interfaces
      columns.tsx          — DataGrid column definitions (list pages only)
      components/          — complex forms and sub-views for this domain
    projects/context.tsx   — ProjectProvider, useProjectId(), useProjectContext()
  pages/                   — one file per route, thin composition layer
  components/
    ui/                    — shadcn primitives (Button, Input, Badge, …)
  shared/
    components/            — domain-free UI (StatusBadge, QueryErrorNotice, ConfirmDialog,
                             CreateButton, RowActions, PageState, MutationErrors,
                             CopyBlock,
                             HistoryTab, HistoryPanel, …)
    hooks/                 — cross-feature hooks (useDeleteTarget, useConfirmAction,
                             useAutoSelectSole, useTextFilter, useIsDarkTheme)
    queryState.ts          — not-found vs. error classification for queries
    mutationErrors.ts      — hasMutationError() for gating a `notice`
    env.ts                 — env-var draft types shared by credential and step editors
    status.ts              — status → color tones (see Color Policy)
    history.tsx            — HistoryEntry and historyColumns (see resource-pages, History tabs)
```

Dependencies point one way: `lib/`, `components/`, `shared/` → `features/` →
`pages/`. A lower layer never imports a higher one — UI that needs a
feature's hooks or types (a DAG of run steps, an env-var editor backed by
credentials) belongs in that feature's `components/`, not in `shared/`.
Between features, keep edges acyclic (`schedules` → `pipelines`, never the
reverse). `eslint.config.js` checks part of this with `no-restricted-imports`:
the layer direction and the `pipelines` → `schedules` ban, for `@/` alias
imports only. Other feature edges and relative `../` imports are not
checked, so review them by hand.

## Adding a New Feature

1. Create `features/<domain>/types.ts`, `api.ts`, `hooks.ts`.
2. Add `columns.tsx` if the feature has a list view with a DataGrid.
3. Add `components/` sub-directory for forms or detail views.
4. Create `pages/<Domain>Page.tsx` using the appropriate DesignKit template.
5. Register the route in `App.tsx`.
6. Export new types through the feature's `api.ts` re-export if other features need them.
