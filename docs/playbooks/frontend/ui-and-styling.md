# UI Components and Styling

> Read this when: writing any JSX, choosing colors, or importing CSS.
> Parent: [components.md#ui](../../architecture/components.md#ui)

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
- `IconButton` from `@/components/ui/icon-button` — icon-only actions. Its tooltip also shows while it is
  disabled; when the label alone does not say what it does or why it is off, add a `hint`
- DesignKit components (`DataBodyTemplate`, `DetailBodyTemplate`, etc.) — page structure

**Never write inline Tailwind to replicate a component's appearance.** If a variant or size is missing, add it to the component — don't work around it with one-off classes.

Text sizes come from the component too: a form field is a `FormField` (label, help and error are its
own), a label without one is a plain `Label`, and the title of a group in an editor's side pane is
`WorkbenchBodyTemplate.Section`. In a table the name has the grid's size and every other text cell is
`text-xs text-muted-foreground`.

## Color Policy

- **Page chrome is fixed**: shells, toolbars, tables, pagination, form groups,
  panels, control sizes, spacing, loading/error/empty states, and action
  placement all come from DesignKit/`components/ui`. If a variant is missing,
  add it there.
- **Semantic status colors live in one place**: `src/shared/status.ts`. Map a
  backend status with `statusTone(status)` and use its class sets
  (`toneText`, `toneFill`, `toneOutline`, `toneAction`, `warningNotice`), or
  show it with `StatusBadge` from `@/shared/components/StatusBadge`. A label
  that is not a state is a plain `Badge`.
- **The palette is DesignKit's**, light and dark (`node_modules/@loykin/designkit/docs/consumer-guide.md`,
  "Shared Token Contract"). The one exception is the dark surfaces and lines in
  `index.css`, a step lighter than DesignKit's; it defines no other color. Tables take
  DesignKit's controls through `src/shared/gridkitAdapter.tsx`.
- **Domain views (DAG, log viewer, YAML/shell editors, charts) may shape
  themselves freely**, but colors still come from semantic theme tokens
  (`bg-card`, `text-muted-foreground`, `border-border`, …) or the tones above.
- These are ESLint errors
  (`no-restricted-syntax` in `eslint.config.js`): raw palette classes
  (`text-red-400`, `bg-green-500/20`, including `white` and `black`, e.g.
  `bg-white`), arbitrary color values (`bg-[#fff]`, `text-[rgb(…)]`,
  `hsl(`, `oklch(`), and bare hex color strings (`'#4b5563'`). Arbitrary
  values that read a theme variable (`bg-[var(--x)]`) are fine. For a
  third-party style prop (React Flow edges, charts), pass a theme variable
  such as `var(--primary)` or `var(--muted-foreground)`. The one exception is
  the modal scrim `bg-black/10` in `components/ui/dialog.tsx`, kept with an
  `eslint-disable-next-line` comment.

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
