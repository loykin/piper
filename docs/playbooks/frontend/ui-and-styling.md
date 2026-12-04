# UI Components and Styling

> Read this when: writing any JSX, choosing colors, or importing CSS.

## UI Components — No Raw HTML, No Custom CSS

**Never use raw HTML elements where a component exists:**

```tsx
// ✗ wrong
<button className="rounded-md bg-primary px-4 py-2 text-sm ...">Submit</button>

// ✓ correct
<Button size="sm">Submit</Button>
```

Always reach for these first:
- `Button` from `@/components/ui/button` — all clickable actions
- `Input`, `Label`, `Badge`, `Switch` from `@/components/ui/` — form controls and display
- `IconButton` from `@/components/ui/icon-button` — icon-only actions
- DesignKit components (`DataBodyTemplate`, `DetailBodyTemplate`, etc.) — page structure

**Never write inline Tailwind to replicate a component's appearance.** If a variant or size is missing, add it to the component — don't work around it with one-off classes.

## Color Policy

- **Page chrome is fixed**: shells, toolbars, tables, pagination, form groups,
  panels, control sizes, spacing, loading/error/empty states, and action
  placement all come from DesignKit/`components/ui`. If a variant is missing,
  add it there.
- **Semantic status colors live in one place**: `src/shared/status.ts`. Map a
  backend status with `statusTone(status)` and use its class sets
  (`toneBadge`, `toneText`, `toneFill`, `toneOutline`, `toneAction`,
  `warningNotice`). Every tone defines a light and a dark shade together.
- **Domain views (DAG, log viewer, YAML/shell editors, charts) may shape
  themselves freely**, but colors still come from semantic theme tokens
  (`bg-card`, `text-muted-foreground`, `border-border`, …) or the tones above.
- A raw palette class (`text-red-400`, `bg-green-500/20`, …) anywhere outside
  `src/shared/status.ts` is an ESLint error (`no-restricted-syntax` in
  `eslint.config.js`).

## CSS Setup

Styles must be imported in `index.css` via `@import`, not in `main.tsx` via JS `import`. Libraries using `@layer` (e.g. gridkit) must be `@import`ed at the very end of `index.css` so their layer priority stays above Tailwind's `@layer base`.

```css
/* index.css — correct order */
@import "tailwindcss";
@import "@loykin/designkit/styles";   /* after tailwindcss */
@import "tw-animate-css";
/* ... other CSS ... */
@import "@loykin/gridkit/styles";     /* last — uses @layer gridkit */
```

## Loading State

Never hide entire page content behind a single loading flag. Render sections independently so each can show its own loading state:

```tsx
// ✗ wrong — flickers on refetch, blocks all sections
const loading = l1 || l2 || l3
{loading ? <Spinner /> : <AllContent />}

// ✓ correct — sections render independently
<Section isLoading={l1} ... />
<Section isLoading={l2} ... />
```
