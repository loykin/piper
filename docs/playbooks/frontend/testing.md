# Frontend Testing

> Read this when: adding tests or deciding which suites to run.
> Parent: [components.md#verification](../../architecture/components.md#verification)

- Unit: `pnpm test` (vitest, `src/**/*.test.ts` and `test/**/*.test.ts`,
  node environment). `test/` holds checks that read the source tree, such as
  the copy-style test. Test
  pure logic — YAML↔draft conversion, validation, formatters, the list
  contract in `lib/api.ts` — not component markup.
- Contract: `pnpm exec tsc -b` type-checks `src/openapi.contract.ts`, which
  fails when a feature type and its OpenAPI schema differ in either direction
  ([data-and-api](data-and-api.md#types-vs-the-openapi-spec)).
- End to end: `pnpm test:e2e` (Playwright; starts `examples/frontend-e2e` on
  :18080 and a preview build on :4173, so both ports must be free).
- Auth-mode end to end: `pnpm test:e2e:auth` runs `e2e-auth/` against a real
  `piper server` with built-in authentication on a fresh SQLite database
  (:18081, preview on :4174). The spec creates the admin account through the
  bootstrap screen, then covers Users and Project Members.
  Notebook steps need only `python3` and network access: like the editor's
  baremetal Notebook template, they build their own venv in `prepare`.
- Golden-path fixtures: `test/e2e/testdata/golden/notebook-template.<runtime>.yaml` is
  the YAML the editor emits for "Notebook Task + pip preset + a numeric
  param"; `test/golden-templates.test.ts` keeps it equal to the editor's
  output and `make test-golden-e2e` submits and runs it on each runtime. After
  an intended template change, regenerate with `GOLDEN_UPDATE=1 pnpm test`.
