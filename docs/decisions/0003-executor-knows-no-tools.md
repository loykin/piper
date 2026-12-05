# 0003. The step executor runs commands only; templates carry tool knowledge

- Status: Accepted
- Date: 2026-10-17

## Context

Code that ran in a notebook failed in a pipeline built from it. The agent
created its own `.task-venv` per step, installed papermill and ipykernel, and
wrote a kernelspec. On docker/k8s that hid the image's packages, and it fought
tools that manage their own environment. The environment had two owners.

## Decision

The executor fetches the source, runs `run.prepare`, runs `run.command` and
collects outputs. What a step sees is a fixed set of `PIPER_*` environment
variables (script path, input and output directories, params), defined in
the [pipelines playbook](../playbooks/backend/pipelines.md#step-contract).
The image (docker/k8s) or the host (baremetal) is the environment. Notebook, script, pip, uv and venv conveniences are editor
templates. Choosing one expands into visible `prepare`/`command` text that the
user owns.

## Alternatives considered

- **Package-manager support in the core** (detect requirements files, pip
  freeze, uv branches). Rejected: the core keeps growing with each tool.
  Metaflow's `@conda`/`@pypi` and Airflow's operator sprawl are the
  cautionary examples.
- **Plugins.** Rejected while every case fits in a command line. Reconsider
  only for a need that cannot be a command and must interlock with the server
  or UI.

## Consequences

- `prepareIsolatedPython`, `NotebookExecutor`, `run.type` and `run.notebook`
  were removed.
- Rules: [pipelines playbook](../playbooks/backend/pipelines.md). Full design:
  [pipeline execution templates](../design/pipeline-execution-templates.md).
