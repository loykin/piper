# Backend Testing

> Read this when: deciding which suites to run before calling a backend change done.

## Golden-path e2e

- `make test-golden-e2e` runs the user's flow (notebook → editor template →
  run) on each runtime against a server configured as shipped (auth, built-in
  store, `workload_token`, non-root jupyter image). Run it when touching the
  agent, executor, snapshot/template handling, or a runtime driver; the
  narrower e2e suites use trusted mode and root images and miss those paths.
