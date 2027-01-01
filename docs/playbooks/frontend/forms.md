# Forms

> Read this when: building a create/edit form or a submitting dialog.
> Parent: [components.md#ui](../../architecture/components.md#ui)

- Validated create/edit forms with multiple fields use React Hook Form with a
  Zod schema and `zodResolver`.
- Never name a form field `root` (lint error). React Hook Form reserves
  `errors.root` for form-level errors and clears it before deciding a submit
  is valid, so a failed check on a `root` field submits empty values. Use a descriptive name
  (`sourceRoot`).
- Render controls from `@/components/ui/` or public DesignKit exports.
- The form lives on a routed page composed with `DataBodyTemplate`.
- Follow the DesignKit playground's **Form Stacked** composition: render a
  direct `DataBodyTemplate.Group layout="stacked"` child with a title and
  description, put the form inside the group, use `space-y-3` field spacing,
  and place compact Cancel/Submit buttons at the form's bottom-right.
- Do not wrap a standard stacked form in `DataBodyTemplate.Body`, constrain it
  with an arbitrary one-off width, or move its submit button into page actions.
- Keep API submission in a feature mutation hook. The page handles navigation
  and user-visible submission errors.
- End the form with `shared/components/FormSubmitBar` (`verb`, `noun`,
  `pending`, `error`, `onCancel`) — never `FormActions` directly (lint
  error): its status line is muted text, so a server error there reads as a
  neutral note. A dialog that submits uses `DialogSubmitFooter` the same way.
- A create page takes its title and last breadcrumb from
  `createCopy(noun, verb)` — the same call the list's `CreateButton` uses —
  so the button, title, breadcrumb, and submit ("New Schedule" → "Create
  Schedule") always agree. `e2e/page-conventions.spec.ts` checks the project
  create flows it lists (credentials, alert rules, schedules, experiments,
  serving, TensorBoards, notebooks, MLflow integrations); add a new flow there. Users,
  members, projects and templates are not covered yet.
- A page or form that loads its resource first (detail, edit, rotate,
  deploy-from-template) renders `shared/components/PageState` until the data
  is there: loading, **not found only for a 404**, otherwise "Failed to
  Load" with Retry — and it keeps the breadcrumbs.

- A pipeline task's Command field is shell text, like Prepare. The draft keeps
  `run.command` as the YAML has it; `commandText` shows it and `shellCommand`
  writes an edit as `[sh, -ec, text]` (`features/pipelines/editor.ts`), so a
  command nobody edited is not rewritten.
- The command of a model service or a TensorBoard runs without a shell and is entered through
  `shared/components/CommandField`, which owns the help text (one argument per
  line, how to run a shell line). Pass what is particular to the field in `note`.
  What runs before it is `shared/components/PrepareField`, shell lines, written by
  `prepareYaml`. On baremetal a form that starts a Python program fills in the lines that
  make its `.venv`, and the command starts from it.
- The server decides whether a submit would replace something (a deploy under
  a name in use answers 409). The form shows that message in `ConfirmDialog`
  and, on confirm, resends with `replace`; it never works it out itself.

- The template editor's draft is the YAML text and the Design model read from
  it (`features/pipelines/draft.ts`). Only a Design edit changes the text, and
  it writes all of it ([ADR 0013](../../decisions/0013-a-design-edit-rewrites-the-template-yaml.md)).
  A field whose value names something else, like a task's name, takes effect on
  blur or Enter, not per key.
- Read From Notebook fills a notebook task's parameters from the cells tagged
  `parameters`, only when pressed. It adds names, never replaces a value, and
  names what a field cannot hold (lists, expressions, `None`).
- Parameters are read and written by `lib/exactNumbers` and fetched with `getExact` or
  `getPagedExact`: a number of JavaScript changes an integer over 2^53.
- A page that holds edits nobody saved has a `shared/components/LeaveDialog`, which asks
  before another page or a reload discards them. Leaving after a submit passes
  `ignoreBlocker`.
- A sweep's trials follow the same pattern (`features/pipelines/trials.ts`): the
  JSON text is what is sent. Each column represents a run. Template values
  stay separate from the overrides so a blank input keeps each task’s default.
  Search filters by parameter name. Overrides Only shows a parameter when
  any run supplies it, even if it equals a default. Both filters affect only
  visibility. Edits preserve the JSON types of all untouched cells.
  `ParamInput` is the field for a run's value: a list when the template
  declares choices.
  A run's name is part of its object, so it cannot move to another run.
  Value Lists only fills the table with every combination. Count the runs
  from the list lengths, and make them only on the click and within the limit.

- The deploy form and the TensorBoard form start a server over a stored folder and share its
  fields, not each other: `features/runs/components/RunArtifactFields`,
  `shared/components/RuntimeFieldset`, `features/credentials/components/EnvironmentSection`,
  `features/system/components/OwnedRuntime`, and `shared/workloadForm.ts` for the YAML of the
  blocks both kinds have. A field only one of them has stays in that form.

## Inline create

When a form needs a resource that may not exist yet (an alert rule's
notification channel), it creates that resource in a dialog over the form
instead of linking away, so nothing typed is lost:

- The resource's form is one component in its feature
  (`features/credentials/components/CredentialForm`), rendered both by its
  create page and by the dialog (`CreateCredentialDialog`). No mode flag:
  the caller passes data (the kinds it can use, first one preselected) and
  callbacks (`onCreated`, `onCancel`). The form keeps its own
  `FormSubmitBar`, in the dialog too.
- `onCreated` receives the created resource; the caller selects it. The
  mutation's own invalidation lists it.
- Render the dialog outside the caller's `<form>`: React bubbles a portal's
  submit event to its React parents.
- Gate the button that opens it with `useCan` on the resource's create
  operation.
