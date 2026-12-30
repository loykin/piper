# Package Layout

> Read this when: adding a package, a public method, or a test suite.
> Parent: [components.md#api](../../architecture/components.md#api)

- The root package `github.com/loykin/piper` is the only public API
  ([P6](../../architecture/overview.md#1-principles-and-sources)): the
  configuration types (aliases of `internal/app`'s and the planes'), the
  domain types its signatures use (`Pipeline`, `RunResult`, `Service`,
  `OwnerResolver`, aliases of the owning `internal/` package's), `New`,
  `NewMember`, and thin `Piper` methods that delegate to `*app.App`. Don't
  add logic there.
- Every other Go package lives under `internal/` (server logic) or `cmd/`
  (binaries). There is no `pkg/`: a package there would look public while
  depending on `internal/`. `scripts/check-no-pkg-dir.sh` (run by
  `make lint`) fails if one comes back.
- `internal/controlplane` composes the control plane: auth and users, the
  project directory and membership, federation, the UI, `/api`, the
  project relay and the Member-scoped system relay.
  `internal/execplane` composes the execution plane: runtimes, background
  work, the Member project and system routers, metrics and the workload
  listener with `/store`. `internal/app` bundles them into one process (a
  Home, a Member) and hands the control plane the execution plane only as
  a Member transport. Tests that need unexported access live next to the
  code they test (`package execplane`, `package controlplane`,
  `package app`, including the `e2e`-tagged in-process suites).
- Black-box suites that drive the built binary, a shipped server config or a
  real cluster (`binary_e2e`, `golden_e2e`, `k8s_e2e`) live in `test/e2e`.
- A new public method is added to the plane that owns it, exposed through
  `internal/app`, and then delegated from the root `Piper`. A type a public
  signature needs gets a public name in the root package (`type X =
  internal.X`); add only the names a signature actually uses.

## Plane import rule

The planes meet only at the Member boundary
([design/control-execution-split.md §1](../../design/control-execution-split.md#1-boundary-rule)).
`scripts/check-plane-imports.sh` (run by `make lint`) checks the non-test
dependencies of each plane with `go list -deps`:

- `internal/controlplane` must not depend on an execution-plane package:
  `internal/execplane`, `internal/queue`, `internal/access`,
  `internal/runlifecycle`, `internal/store/execstore`, `internal/storage`,
  `internal/notebook`, `internal/serving`, `internal/tensorboard`, `internal/history`, `internal/template`,
  `internal/schedule`, `internal/pipeline/run`, `internal/experimentchart`, `internal/statsapi`.
- `internal/execplane` must not depend on a control-plane package:
  `internal/controlplane`, `internal/store/controlstore`, `internal/auth`,
  `internal/federation`.

Shared code both planes use (`internal/httpx`, `internal/membertunnel`,
`internal/memberclient`, `internal/projectclient`, `internal/store`'s
plane-neutral part, `internal/project`, `internal/security`) imports neither plane.
When the script fails, move the shared piece into a neutral package rather
than adding an exception. A new package that belongs to one plane is added
to the script's list for that plane. Tests may cross: execution-plane route
tests build a real control-plane Home in front of the execution plane.

## Driver import rule

Domain packages do not depend on runtime drivers
([P6](../../architecture/overview.md#1-principles-and-sources)).
`scripts/check-driver-imports.sh` (run by `make lint`) checks the non-test
dependencies of every package with `go list -deps`:

- Runtime drivers are the implementations behind a driver contract and
  what composes them: `internal/pipeline/pipelinedriver/{baremetal,docker,k8slauncher}`,
  `internal/hostserver/…` (the life of a notebook server or service on this host, with
  its engines `docker` and `process`),
  `internal/notebook/notebookdriver/…`, `internal/notebook/dispatch/…`,
  `internal/folderserver/{host,k8s}`,
  `internal/pipelinedispatch`, `internal/directruntime`,
  `internal/k8sruntime/…` and the Docker client `internal/docker`.
- Only the composition roots depend on them: `internal/execplane`
  (`runtime_composition.go` picks the implementations), and what builds
  on it (`internal/app`, the root package, `cmd/`, `examples/`). Drivers
  may depend on each other.
- A domain package names only the contract it owns or consumes: the
  queue dispatches through `queue.ExecutionBackend`, which
  `internal/pipelinedispatch` implements; notebooks through `notebook.Driver` and
  serving and tensorboard through `folderserver.Driver`. A new driver package is added to the script's list.

## Runtime name rule

The runtime is chosen once, by `internal/execplane/runtime_composition.go`
([runtime-drivers](runtime-drivers.md#one-runtime-chosen-once)). The names
(`manifest.RuntimeBaremetal/Docker/K8s`) live in `internal/manifest/runtime.go`;
`internal/execplane` and `cmd/piper/config` alias them.
`scripts/check-runtime-names.sh` (run by `make lint`) fails on a runtime-name
string literal, a comparison or `case` against a runtime-name constant, or a
comparison of / switch on `Runtime.Type` or `Placement.Runtime` in any
non-test Go file except the allow-list in the script: the names file,
composition, and the two config validators and the CLI config builder. Driver
packages are not allow-listed: they pass their own name as a value
(`manifest.ValidateRuntimePlacement(p, manifest.RuntimeDocker)`). For the
frontend it fails on `runtime.type` or a runtime-name literal outside the
authoring forms listed in the script. When it fails, move the difference
into the owner's implementations (a method on its driver or backend) rather
than extending the allow-list.
