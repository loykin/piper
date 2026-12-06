# Backend Testing

> Read this when: deciding which suites to run before calling a backend change done.
> Parent: [components.md#verification](../../architecture/components.md#verification)

## Golden-path e2e

- `make test-golden-e2e` runs the user's flow (notebook → editor template →
  run) on each runtime against a server configured as shipped (auth, built-in
  store, `workload_key`, non-root jupyter image). Run it when touching the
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
- Docker e2e tests in `internal/app` (tag `e2e`) skip unless their image
  env is set; run them when touching workload access, serving or the
  Member listener. They need a Linux agent binary
  (`make build-linux-arm64`/`build-linux-native`,
  `PIPER_DOCKER_AGENT_BINARY=$PWD/bin/piper-<arch>`):
  `TestE2E_DockerServingFromUpload` (`PIPER_SERVING_DOCKER_E2E_IMAGE`, an
  image with python) and `TestE2E_HomeWithDockerMemberWorkloadListener`
  (`PIPER_PIPELINE_DOCKER_E2E_IMAGE`, e.g. `alpine:3.20`; on a Linux
  daemon `PIPER_GOLDEN_DOCKER_HOST` names the bridge gateway).
- Listener tests: `TestWorkloadListenerServesOnlyWorkloadRoutes`
  (`internal/app/workload_access_test.go`) starts `App.Serve` on two real
  ports and checks that the workload listener answers 404 for `/api`, the
  UI and project proxies (trusted mode, valid project token) and that the
  control listener has no `/store`; `TestMetricsAuthAcceptsMetricsTokenOnly`
  covers `/metrics` on both. A test that serves `/store` uses
  `App.WorkloadHandler`, not `App.Handler`. A test or harness that starts a
  server (`Serve`, `piper server`) sets `runtime.workload_addr` to a free
  port as well as `server.http_addr`, and a docker/k8s harness points
  `runtime.workload_url` at that workload port (k8s: the `piper-workload`
  Service).
- Repository code is tested by the shared suites in `internal/store/repotest`,
  which run on both SQLite and Postgres; a new repository adds its suite there
  and runs it against the plane that owns the table (`store.OpenControl` or
  `store.OpenExecution`). The Postgres tests (tag `integration`) open both
  planes on one database, which is also how a shared DSN runs.
- A project in an `internal/app` test exists the way `POST /projects` makes
  it: the owner's `projects` row (`App.CreateProject`) and then the
  directory entry (`seedProject` does both for a bundled App). A test for a
  remote owner creates the row on that Member, never on the Home.
