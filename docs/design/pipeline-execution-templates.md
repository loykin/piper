# Pipeline Execution Model — Simple Core, Convenience Through Templates

> Status: Implemented (2026-10-17) — core reduction, editor templates, pip/uv presets, environment defaults. Where this design and the code differ, the code and the [pipelines playbook](../playbooks/backend/pipelines.md) win. Not implemented: the `notebook` artifact viewer hint (§6). The editor's uv preset text differs from §5; the editor templates in `frontend/src/features/pipelines/editorModel.ts` are authoritative.

## 1. Problem

Code that ran in a notebook did not run in a pipeline built from a template
(sklearn `ModuleNotFoundError`). The cause: **the environment had two owners**.

- The notebook server uses the image (docker/k8s) or the volume's `.venv` (baremetal) as its environment.
- For a pipeline step, the agent created a fresh `.task-venv` every time
  (`internal/pipeline/worker/agent/runner.go:prepareIsolatedPython`), installed setuptools,
  papermill and ipykernel, wrote a kernelspec, and ran inside it.
  Without `--system-site-packages`, docker/k8s steps **could not even see packages installed in the image**.
  It also conflicted with tools that create their own venv, such as `uv sync`.

Patching this with "package manager support" (detecting requirements.txt, pip freeze, uv branches, …)
keeps growing the core, and that growth tangles things again.

## 2. Principles

- Intuitive and simple. Use visible defaults; no hidden rules or guessing.
- The core only executes. Tool-specific knowledge (papermill, pip, uv, conda) stays out of the core.
- Convenience comes from **templates**. A template expands into visible text in the step YAML.
  Templates carry the flexibility; the core contract keeps things consistent.
- Each fact is stored in one place. A template is copied into the pipeline YAML the moment it is chosen;
  later changes to the template do not affect existing pipelines.

## 3. References

| Reference | Take | Don't take |
|---|---|---|
| Argo Workflows | The engine handles only image + command + env. Reuse is through WorkflowTemplate | — |
| KFP / Elyra | The image is the environment. `packages_to_install` compiles into a visible command | Elyra bootstrapper's hidden papermill install |
| SageMaker Notebook Jobs | The job uses the same image the notebook used | Managed image catalog (too much for now) |
| Databricks | Compute owns the environment; jobs just attach | Existing jobs break when the shared environment changes |
| Metaflow `@conda`/`@pypi` | — | A cautionary example: environment management in the core grew the complexity |
| Airflow `PapermillOperator` | — | Version-compatibility problems from a growing set of tool-specific operators and plugins |

## 4. Core contract (same for all three runtimes)

For one step, this is all the core does.

1. **Environment**
   - docker/k8s: start a container from `driver.<runtime>.image` and use the image's default python/PATH as-is.
   - baremetal: run in the host environment, in the step's working directory.
2. **Input delivery**: fetch the source (snapshot/git) into the working directory and place input artifacts and parameters.
3. **Execution**: run each command in `run.prepare` in order, then `run.command`.
4. **Collection**: upload `outputs` and report logs and status.

The environment variables given to a step are the whole contract. The list
is kept in one place, the [step contract in the pipelines playbook](../playbooks/backend/pipelines.md#step-contract).
This design added `PIPER_PARAMS_FILE` (a YAML file with all parameters,
types preserved) to the variables that already existed.

### Removed from the core

- `prepareIsolatedPython`: venv creation, setuptools/papermill/ipykernel install, `writeVenvKernelSpec`
- `NotebookExecutor`: papermill argument assembly. Running a notebook becomes a command produced by a template.
- `ExecConfig.PapermillBin`, `PythonBin`, `JupyterDataDir`, `PIPER_PAPERMILL`
- The spec's `run.type` and `run.notebook`. The entry file is `run.path` only.
  The editor's node display (notebook icon, `.ipynb` file picker) is decided by file extension.
  Pre-release, so no legacy-compatibility path. `examples/` and e2e move together.

## 5. Templates

A template is a step-definition fragment built into the frontend. Choosing one expands it into the step YAML;
from then on it is treated exactly like text the user wrote. It is not stored in the backend (phase 1).

There are two independent kinds, so the number of combinations does not grow.

**Execution templates** (fill `command` and `outputs`)

| Name | Expands to |
|---|---|
| Notebook (papermill) | prepare: `python3 -m pip install -q papermill ipykernel`<br>command: `papermill --log-output "$PIPER_SCRIPT_PATH" "$PIPER_OUTPUT_DIR/executed.ipynb" -f "$PIPER_PARAMS_FILE"`<br>outputs: `executed-notebook: executed.ipynb` |
| Python script | command: `python3 "$PIPER_SCRIPT_PATH"` |
| Command | command: `echo "hello from piper"` |

**Prepare presets** (append text to `prepare` only)

| Name | Appended command |
|---|---|
| pip requirements | `python3 -m pip install -r requirements.txt` |
| uv | `uv pip install --system -r pyproject.toml` (exact form confirmed by running it during implementation) |
| baremetal venv | Create `python3 -m venv .venv`, then run later commands through `.venv/bin/` |

The editor's visible defaults follow the same principles.
- The docker/k8s step image is prefilled with the source notebook's image — a value the user already chose.
- Presets are never chosen or recommended based on which files exist.

Example: a step with the Notebook template

```yaml
- name: train
  run:
    path: train_iris.ipynb
    prepare:
      - [python3, -m, pip, install, -q, papermill, ipykernel]
      - [python3, -m, pip, install, -q, -r, requirements.txt]   # pip preset
    command:
      - sh
      - -c
      - papermill --log-output "$PIPER_SCRIPT_PATH" "$PIPER_OUTPUT_DIR/executed.ipynb" -f "$PIPER_PARAMS_FILE"
  params:
    n_estimators: 120
  outputs:
    - name: executed-notebook
      path: executed.ipynb
    - name: model
      path: model.pkl
```

If the image already has papermill, the first prepare line finishes immediately. To avoid installing every time,
bake it into the image and delete that line. That choice belongs to the user.

## 6. Why not plugins, and when to reconsider

Running papermill is fully expressed by one command line, so a template is enough.
A plugin needs an interface, loading and versioning in the core, and on docker/k8s the plugin code
has to be shipped to the agent inside the container.

Consider plugins **only when a real requirement appears that cannot be expressed as a command and must interlock with the server or UI**.
Showing an executed notebook on screen is an artifact-viewer problem, not an execution problem.
It is solved by adding `notebook` to the existing `Artifact.type` viewer hint.

## 7. Non-goals

- Detecting and auto-installing requirements.txt, pyproject.toml, environment.yml
- Capturing `pip freeze` at template submit
- Sharing or snapshotting the notebook's `.venv` or container with the pipeline
- A runtime image catalog (Elyra-style). Review separately if it becomes necessary.

## 8. baremetal isolation — decision: option A

On baremetal, the template's `prepare` creates the venv; the core knows nothing about venvs.
The baremetal variant of the Notebook template registers a dedicated kernel (`piper-step`) inside the venv
and runs `papermill -k piper-step`. Otherwise, if the host user's `python3` kernelspec points at a different
python (this dev machine's actually points at a nonexistent `/usr/local/bin/python3`),
that kernel gets picked instead. That was why the old core wrote kernelspecs itself;
the handling has now moved into visible template text.
The venv is kept for later runs since [reuse-prepare](reuse-prepare.md).

## 9. Verification: golden-path e2e

The contract itself is pinned by a test. On each of the three runtimes:

1. Put an `import sklearn` notebook and a `requirements.txt` in the notebook workspace.
2. Build a template in the UI editor with the Notebook template and the pip preset.
3. The run ends `success` and has the `model.pkl` and `executed.ipynb` artifacts.
   (The current golden test checks `executed.ipynb` only; extending it through serving is step 10 of `docs/architecture/overview.md` §8.)
4. Reopening it with New Version does not lock the Design tab.

Use real-world conditions: a non-root `jupyter/*` image and a configured `workload_key`.

## 10. Order

1. ~~Critical: snapshot fetch token, task.json permissions~~ done (2026-10-17)
2. ~~Reduce the core execution model + add `PIPER_PARAMS_FILE`~~ done
3. ~~Editor: palette template expansion, Prepare field, pip/uv presets (adding files to deps), image/namespace defaults~~ done
4. ~~Golden-path e2e~~ done — `make test-golden-e2e` (`test/e2e/golden_path_e2e_test.go`), CI `golden-e2e` and `k8s-e2e` jobs
5. Later, separately: a single YAML handling path, and cleanup of duplicated logic and defaults
