# Package Layout

> Read this when: adding a package, a public method, or a test suite.
> Parent: [components.md#api](../../architecture/components.md#api)

- The root package `github.com/loykin/piper` is the public embedding API
  only: the configuration types (aliases of `internal/app`'s and the
  planes'), `New`, `NewMember`, and thin `Piper` methods that delegate to
  `*app.App`. Don't add logic there.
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
  `internal/app`, and then delegated from the root `Piper`; don't put new
  `internal/*` types in public signatures.

## Plane import rule

The planes meet only at the Member boundary
([design/control-execution-split.md §1](../../design/control-execution-split.md#1-boundary-rule)).
`scripts/check-plane-imports.sh` (run by `make lint`) checks the non-test
dependencies of each plane with `go list -deps`:

- `internal/controlplane` must not depend on an execution-plane package:
  `internal/execplane`, `internal/queue`, `internal/access`,
  `internal/runlifecycle`, `internal/store/execstore`, `pkg/storage`,
  `pkg/notebook`, `pkg/serving`, `pkg/viewer`, `pkg/template`,
  `pkg/schedule`, `pkg/pipeline/run`.
- `internal/execplane` must not depend on a control-plane package:
  `internal/controlplane`, `internal/store/controlstore`, `pkg/auth`,
  `pkg/federation`.

Shared code both planes use (`internal/httpx`, `internal/membertunnel`,
`internal/memberclient`, `internal/projectclient`, `internal/store`'s
plane-neutral part, `pkg/project`, `pkg/security`) imports neither plane.
When the script fails, move the shared piece into a neutral package rather
than adding an exception. A new package that belongs to one plane is added
to the script's list for that plane. Tests may cross: execution-plane route
tests build a real control-plane Home in front of the execution plane.
