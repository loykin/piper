# Package Layout

> Read this when: adding a package, a public method, or a test suite.
> Parent: [components.md#api](../../architecture/components.md#api)

- The root package `github.com/loykin/piper` is the public embedding API
  only: the configuration types (aliases of `internal/app`'s), `New`, and
  thin `Piper` methods that delegate to `*app.App`. Don't add logic there.
- `internal/app` composes the server: runtimes, background work, HTTP
  routes, metrics and the `/store` group. Tests that need unexported access
  live next to it (`package app`, including the `e2e`-tagged in-process
  suites).
- Black-box suites that drive the built binary, a shipped server config or a
  real cluster (`binary_e2e`, `golden_e2e`, `k8s_e2e`) live in `test/e2e`.
- A new public method is added to `internal/app` and then delegated from the
  root `Piper`; don't put new `internal/*` types in public signatures.
