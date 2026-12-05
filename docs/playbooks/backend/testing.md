# Backend Testing

> Read this when: deciding which suites to run before calling a backend change done.
> Parent: [components.md#verification](../../architecture/components.md#verification)

## Golden-path e2e

- `make test-golden-e2e` runs the user's flow (notebook → editor template →
  run) on each runtime against a server configured as shipped (auth, built-in
  store, `workload_token`, non-root jupyter image). Run it when touching the
  agent, executor, snapshot/template handling, or a runtime driver; the
  narrower e2e suites use trusted mode and root images and miss those paths.

## Other suites CI runs

- `go test ./...` and the in-process `go test -tags=e2e ./...` suites
  (`internal/app`), including the contract tests that must stay green:
  `list_contract_test.go`, `missing_resource_contract_test.go`,
  `internal_error_contract_test.go`, `openapi_routes_test.go`.
- `binary_e2e` (`test/e2e`, against the built binary), `example_e2e`
  (`examples/`), `k8s_e2e` (kind cluster), and the docker/process driver
  e2e tests for notebooks and serving. See `.github/workflows/ci.yml` for
  the exact commands.
- Repository code is tested by the shared suites in `internal/store/repotest`,
  which run on both SQLite and Postgres; a new repository adds its suite there.
