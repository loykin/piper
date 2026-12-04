# Backend Playbooks

Rules for Go code, one file per area. Read the files for the area you are
changing before you change it. [The architecture overview](../../architecture/overview.md)
defines data ownership, storage keys and what each workload receives. When a
playbook and the overview disagree, the overview wins; fix the playbook in the
same change.

| Playbook | Read this when |
|---|---|
| [package-layout](package-layout.md) | Adding a package, a public method, or a test suite |
| [api-conventions](api-conventions.md) | Adding or changing an HTTP handler or client; the contract is [openapi.yaml](../../reference/openapi.yaml) |
| [runtime-drivers](runtime-drivers.md) | Changing any pipeline, notebook or serving driver, or anything that talks to the K8s API, the Docker daemon or a subprocess |
| [pipelines](pipelines.md) | Changing the step agent/executor, pipeline storage, schedules, or template Run/Deploy/Sweep |
| [notebooks](notebooks.md) | Changing notebook servers, volumes, history, the notebook proxy, or MCP executions |
| [serving](serving.md) | Changing ModelService deploy, its drivers, status or history |
| [storage](storage.md) | Touching the artifact store, `storage:` config, `OutputDir`, or local run files |
| [manifests](manifests.md) | Changing the Pipeline/Notebook/ModelService YAML kinds, validation, or workload names |
| [deletion](deletion.md) | Adding a delete path, a `deleted_at` column, an FK, or a retention job |
| [testing](testing.md) | Deciding which suites to run before calling a change done |

Before signing off, follow the [adversarial QA playbook](../qa/adversarial-qa.md).
