# Backend Testing

> Read this when: deciding which suites to run before calling a backend change done.
> Parent: [components.md#verification](../../architecture/components.md#verification)

## Golden-path e2e

- `make test-golden-e2e` runs the user's flow (notebook → editor template →
  run) on each runtime against a server configured as shipped (auth, built-in
  store, `workload_key`, non-root jupyter image). Run it when touching the
  agent, executor, snapshot/template handling, or a runtime driver; the
  narrower e2e suites use trusted mode and root images and miss those paths.
- `make test-golden-e2e` also runs the boundary e2e (`runGoldenBoundary`:
  serve → Restart keeps the deployed run; the example pipeline is served and
  its files answer 409 to a delete; another project's ids → 404;
  project delete removes rows and `projects/<p>/` objects) as subtests of
  `TestGoldenPath_*`, in a project `golden` that it creates.
- `TestGoldenPath_HomeMember{Baremetal,Docker}` run the same flow and
  boundary checks through a control-plane-only Home and a remote Member
  (two `piper server` processes, zero-config tunnel TLS, a token from
  `piper member token`); the delete checks read the Home's `control.db`
  and the Member's `execution.db` and data roots.

## Other suites CI runs

- `go test ./...` and the in-process `go test -tags=e2e ./...` suites
  (`internal/execplane`, `internal/controlplane`, `internal/app`), including the contract tests that must stay green:
  `list_contract_test.go`, `missing_resource_contract_test.go`,
  `internal_error_contract_test.go`, `openapi_routes_test.go`,
  `openapi_schemas_test.go`.
- `openapi_schemas_test.go` (`internal/execplane`) holds `openAPISchemaTypes`,
  the table from every `components.schemas` entry to the Go type its handler
  serializes or decodes. `TestOpenAPISchemasMatchGoTypes` compares each
  schema with the type's JSON encoding both ways (keys, JSON kinds, nested
  `$ref`s to their mapped type) and fails on an unmapped schema;
  `TestOpenAPIResponsesCarryNoSecrets` fails on a secret-named string field
  in any response type; `TestOpenAPIBodiesAreComponentSchemas` fails on a
  JSON body declared inline in `paths`;
  `TestOpenAPISchemaTypesAreNotPersistenceModels` fails when a mapped type
  reaches a field with a `db` tag, and `TestPersistenceModelsHaveNoJSONTags`
  when a struct under `internal/` has both a `db` and a `json` tag. A new
  body adds a schema and a row naming the handler's type.
- `binary_e2e` (`test/e2e`, against the built binary), `example_e2e`
  (`examples/`), `k8s_e2e` (kind cluster), the docker/process driver
  e2e tests for notebooks and serving, and the engine contract on a real Docker
  daemon (`TestDockerEngineE2E_Contract`). See `.github/workflows/ci.yml` for
  the exact commands.
- The user guide runs in CI: a manifest shown in `docs/guide` is a part of a file
  in `examples/guide` (`TestGuideShowsTheExamples`), and the files run on bare
  metal (`examples/guide_e2e_test.go`) and on Kubernetes (`TestK8sE2E_Guide`). A
  feature a user writes in a manifest gets a page, a file and a test there.
- `runStoreTests` (`internal/storage`) is the contract every store keeps.
  `TestS3Store` runs it on an in-process fake; after a change to `S3Store` or
  its SDK also run `scripts/test-s3.sh`, which runs it on SeaweedFS in Docker
  with versioning off and on, as CI does. For another server set
  `PIPER_S3_E2E_URL` to an `s3://` URL of an empty bucket, as `storage.url`
  takes it.
- `statstest.Contract` (`internal/statsstore/statstest`) is the contract every
  metric store keeps. It runs on SQLite with the unit tests and on PostgreSQL
  with the integration tests. After a change to an external store run
  `scripts/test-metric-stores.sh`, which runs it on real servers in Docker, all
  of them, as CI does, or those named, and ends with `passed` or `FAILED` for each. What a
  store must do goes into the contract, not into a test of one store. A new
  store is supported when it passes there.
- Docker e2e tests in `internal/execplane` (tag `e2e`) skip unless their image
  env is set; run them when touching workload access, serving or the
  Member listener. They need a Linux agent binary
  (`make build-linux-arm64`/`build-linux-native`,
  `PIPER_DOCKER_AGENT_BINARY=$PWD/bin/piper-<arch>`):
  `TestE2E_DockerServingFromUpload` (`PIPER_SERVING_DOCKER_E2E_IMAGE`, an
  image with python) and `TestE2E_HomeWithDockerMemberWorkloadListener`
  (`PIPER_PIPELINE_DOCKER_E2E_IMAGE`, e.g. `alpine:3.20`; on a Linux
  daemon `PIPER_GOLDEN_DOCKER_HOST` names the bridge gateway).
- Listener tests: `TestWorkloadListenerServesOnlyWorkloadRoutes`
  (`internal/app/app_test.go`) starts the bundled `App.Serve` on two real
  ports and checks that the workload listener answers 404 for `/api`, the
  UI and project proxies and that the control listener has no `/store`;
  `TestMetricsAuthAcceptsMetricsTokenOnly` (`internal/execplane`) covers
  `/metrics` on both, and `TestWorkloadStoreRoutes` the project-token
  scope of `/store`. A test that serves `/store` uses
  `WorkloadHandler`, not the Home's handler. A test or harness that starts a
  server (`Serve`, `piper server`) sets `runtime.workload_addr` to a free
  port as well as `server.http_addr`, and a docker/k8s harness points
  `runtime.workload_url` at that workload port (k8s: the `piper-workload`
  Service).
- Repository code is tested by the shared suites in `internal/store/repotest`,
  which run on both SQLite and Postgres; a new repository adds its suite there
  and runs it against the plane that owns the table (`controlstore.Open` or
  `execstore.Open`). The Postgres tests (tag `integration`) open both
  planes on one database, which is also how a shared DSN runs. CI runs them with
  the unit tests. What a repository must do goes into the suite, not into a test
  of one database: a method that no suite calls is not known to work on both.
- A Postgres integration test gets its database from
  `internal/testutil/pgtest`: the test binary starts one server
  (`pgtest.Start`, in `TestMain` when several tests share it) and each test
  takes an empty database on it (`NewDatabase`). Do not start a container
  per test: every start is a chance to miss the readiness budget on a busy
  Docker host, and a full integration run multiplies that by the number of
  tests (about 25 starts per run before; the likely cause of single
  `_Postgres` tests failing once and passing on rerun). `pgtest` also owns the readiness wait (the second "ready" log line,
  then the published port answering), so a new suite does not pick its own.
- A project in an `internal/execplane` test exists the way `POST /projects`
  makes it: the owner's `projects` row (`App.CreateProject`) and then the
  directory entry (`seedProject` does both for an execution plane with a
  test Home in front, `newTestPiper`). A test for a remote owner
  (`newTestMember`, reached over the real tunnel) creates the row on that
  Member, never on the Home.
- Route tests run over both transports: the in-process Local Member and a
  remote Member over the real tunnel (`relayOwners`, `systemOwners`).
  This covers the project relay and the Member-scoped system routes
  (`/api/system/federation/members/{m}/…`).
- A test that starts a Home tunnel serves TLS the way a Home does by
  default: `membertunnel.ServerOptions` with the Home's generated
  certificate (`membertunnel.LoadOrCreateCertificate(t.TempDir())`), and
  its Members dial `https://` without `Config.CAFile`, authenticated by
  the channel-bound enrollment proof (`startTunnelHome` in
  `internal/execplane` does this). Tests of the `home.ca_file` path use
  `testutil.TLSCert` as the CA; tests of `home.allow_insecure_tunnel` use
  `membertunnel.InsecureServerOptions` and an `http://` URL.
- Plane lint: `make lint` runs `scripts/check-plane-imports.sh`
  ([package-layout](package-layout.md#plane-import-rule)); a new
  dependency from one plane on the other fails it.
- Driver lint: `make lint` runs `scripts/check-driver-imports.sh`
  ([package-layout](package-layout.md#driver-import-rule)); only the
  composition roots may depend on a runtime driver.
- Host-server lint: `make lint` runs `scripts/check-host-servers.sh`
  ([runtime-drivers](runtime-drivers.md#lifecycle-and-reporting)); a package of
  notebooks or serving that waits for a container or supervises a process fails it.
- Run-end lint: `make lint` runs `scripts/check-run-end.sh`
  ([pipelines-queue](../../architecture/components.md#pipelines-queue)); a
  second caller of `FinalizeStatusCAS` fails it.
- Delete lint: `make lint` runs `scripts/check-delete.sh`
  ([retention-deletion](../../architecture/components.md#retention-deletion)); deleting the
  files of a run or project outside `internal/projectfiles` fails it.
- Fuzz tests run their kept inputs with every `go test`, and `.github/workflows/nightly.yml`
  searches for new ones every night; add a new fuzz test to its list. An input that fails there is an
  artifact of the run: commit it with the fix. After a change to what they cover, search yourself,
  for example
  `go test ./internal/storage -run '^$' -fuzz FuzzLocalStoreIsAnObjectStore -fuzztime 1m`.
- What deletes runs is tested with steps in any order against a model
  (`internal/rundelete/order_test.go`). Add a step there for whatever new thing uses a run or keeps it.
- Outbound lint: `make lint` runs `scripts/check-outbound.sh`
  ([api-conventions](api-conventions.md#calling-user-entered-urls)); IP
  classification outside `internal/outbound`, or an HTTP client built
  outside its allow-list, fails it.
- CI job `app-docker-e2e` runs the docker-backed in-process e2e
  (`internal/app`, `internal/execplane`) and the docker pipeline driver e2e.
- The control-plane-only Home is covered by `TestControlPlaneOnlyHome` and
  the e2e `TestE2E_ControlPlaneOnlyHomeWithMember` (`internal/app`), and its
  config by `TestValidateControlPlaneOnlyHome` (`cmd/piper/config`).
