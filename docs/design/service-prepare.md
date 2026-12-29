# A service installs what its program needs

> Status: Implemented

## Problem

A pipeline step and a notebook can install packages before they run. A service and a TensorBoard cannot:

| | Before the program | Where it runs on baremetal |
|---|---|---|
| Pipeline step | `run.prepare` | a work directory of its own, new for every attempt |
| Notebook | `spec.prepare.steps`; on baremetal Piper also makes a `.venv` with JupyterLab | its volume |
| Service, TensorBoard | nothing | the directory that `piper server` was started in |

On docker and k8s the image has the packages. On baremetal only the host has them, so:

- A step makes a `.venv`, installs scikit-learn and trains a model. Deployed on the same host, the model
  is loaded by the host's `python3`, which has no scikit-learn, or another version of it. The first does
  not start; the second can fail to load the model or predict something else.
- The TensorBoard start form runs `tensorboard` from the host's `PATH`. On a machine this was tried on, that is
  a script of 2020 whose Python is gone.
- A user who makes a `.venv` in a `sh -c` line of `run.command` today makes it in Piper's own directory,
  where all services share it.

No decision says that a service has none: the history and the ADRs do not mention it. The
[guide](../guide/prepare.md) only stated it.

Others install at the start as well. SageMaker's TensorFlow container
[installs](https://aws.github.io/deep-learning-containers/tensorflow/inference/deployment/sagemaker/)
`code/requirements.txt` of the model archive before it takes requests. `mlflow models serve`
[makes an environment](https://mlflow.org/docs/latest/ml/deployment/deploy-model-locally/) with the manager
that `--env-manager` names. TorchServe has it per model as an option, and its
[FAQ](https://docs.pytorch.org/serve/FAQs.html) advises to install beforehand in production. That is our
advice for docker and k8s too: an image that has the packages.

## Non-goals

- Knowledge of Python, pip or uv in the server ([ADR 0003](../decisions/0003-executor-knows-no-tools.md)).
  Piper runs the commands that are written; the forms fill them in as visible text.
- Finding and installing the model's `requirements.txt` by itself. That would be a hidden rule.
- An environment that services share, or that is kept between starts.
- Changing the notebook's `prepare.steps`, or making a venv for a service as for a notebook.
- A setting for the start limit. It can come later: the number is in one place
  (`folderserver.StartLimit`).

## Design

### The manifest

`run.prepare` of a ModelService and of a TensorBoard is the list a pipeline step has: programs with their
arguments, run in order before `run.command`.

```yaml
kind: ModelService
spec:
  model:
    from_artifact: {pipeline: train, run: latest, step: fit, artifact: model}
  run:
    prepare:
      - [python3, -m, venv, .venv]
      - [.venv/bin/python, -m, pip, install, -q, --disable-pip-version-check, -r, $PIPER_MODEL_DIR/requirements.txt]
    command: [.venv/bin/python, $PIPER_MODEL_DIR/serve.py]
```

- The commands get the environment of `run.command`, and `$NAME` in them is expanded in the same way.
- An empty entry is refused with `run.prepare[1] is empty`, a 400.
- When one fails, `run.command` does not run and the server ends as it does when its program fails: the
  reason is the last line of its log, and k8s starts the container again.
- They run at every start, a restart included.

`folderserver.Spec` gets the list. The managers of serving and TensorBoard hand on what was written; each
keeps its own manifest type.

### It runs inside the workload

[execution-model](../architecture/execution-model.md) says so for everything a workload needs before it
serves. With a `prepare` the workload is one `sh` script that runs the commands and becomes the program with
`exec` (`process.LaunchArgs`); the three drivers start it in place of the program. So `starting`, a stop in the middle of an
install, the log, and a restart of Piper need no code. Without a `prepare` the program is started directly,
as today: an image without a shell still works.

Notebooks have this script already, in `notebook.BuildLaunchScript`. It moves to `internal/process`, takes
the commands as argument lists, and both use it. One thing in it changes: it writes the arguments into the
script, in quotes. A credential reaches a k8s pod as `$(NAME)`, which the kubelet replaces after Piper has
quoted, so a value with a `'` would end the quotes and the rest would run as shell. The arguments are handed
to the script as its parameters instead and never parsed, as `ProcessSupervisor.Start` does.

### A work directory on baremetal

A container has a filesystem of its own that starts from the image and is gone at its end. A process gets the
same: `hostserver/process.Engine` runs a server without a directory of its own in
`<data_dir>/serving-processes/<project>__<name>/` (`tensorboard-processes/` for a TensorBoard), beside the
files it already keeps there.

- `Run` makes it, empty. What a crash left behind is removed first.
- It goes where the engine ends the rest of what it keeps of a server: when the process exits, is stopped, or
  is found dead at startup. Only the log stays. Deleting the service has nothing more to do.
- A server that Piper takes over after a restart keeps it.
- A notebook names its directory, its volume, so it gets none, and the engine still does not know what it runs.
- Every service has it, with or without `prepare`: which directory a program starts in must not depend on
  another field.

Names of projects and services have no dot, so the directory never meets the engine's `.pid`, `.meta.json`
and `.log` files.

### The start limit includes it

A server has 10 minutes from its start to answer `health_path`, on every runtime. That stays, with `prepare`
inside it. On baremetal pip's own cache makes the second start short. Whoever needs longer, for example for
CUDA packages on a slow line, uses an image or an environment on the host. On k8s a retry starts from nothing,
so there the advice is the image.

This is a limit and not a defect. The other way, no limit when there is a `prepare`, as for notebooks, would
let a service whose server never answers stay `starting` for ever.

### The forms

The Deploy and the Start TensorBoard form get the field **Prepare**, one shell line each, above Command. It
is one shared part; the pipeline editor's `pip` lines are the model for what it fills in.

| Form | On baremetal | On docker and k8s |
|---|---|---|
| Custom (Python) | `python3 -m venv .venv`; command `.venv/bin/python $PIPER_MODEL_DIR/serve.py` | empty; `python3 …` as today |
| Button **pip** | adds the line that installs `$PIPER_MODEL_DIR/requirements.txt` with `.venv/bin/python` | the same with `python3` |
| TensorBoard | venv, `pip install tensorboard`; command `.venv/bin/tensorboard …` | empty |
| MLflow, Triton, TorchServe, vLLM | empty; the program must be on the host, as today | empty |

The last row stays because Triton is not a Python package, TorchServe needs Java, vLLM takes longer to
install than the limit allows on many lines, and `mlflow models serve` looks for its web server on the `PATH`,
which a program started from a `.venv` by its path does not have. A user who has tried it can write the lines.

### Limits

- A start needs the package index, or pip's cache and the index's answer. A service in production on a host
  without internet names an environment of the host in its command, as today.
- Versions are those of `requirements.txt`. If a step does not write one beside the model, nothing connects
  the packages of the training with those of the service.

## Tree nodes changed

- L1: [serving](../architecture/components.md#serving) and
  [tensorboard](../architecture/components.md#tensorboard): `run.prepare`.
  [notebooks](../architecture/components.md#notebooks): the script is in `internal/process`.
  [ui](../architecture/components.md#ui): the field.
- [execution-model](../architecture/execution-model.md): a server on baremetal has a work directory, and a
  stop deletes it.
- L2: [manifests](../playbooks/backend/manifests.md) (`run.prepare` is the same in three kinds),
  [runtime-drivers](../playbooks/backend/runtime-drivers.md) (the script, the directory),
  [serving](../playbooks/backend/serving.md), [notebooks](../playbooks/backend/notebooks.md) (where the
  script is), [forms](../playbooks/frontend/forms.md) (the shared part).
- [guide/prepare.md](../guide/prepare.md): "A service" is rewritten and gets an example that CI runs. README:
  `tensorboard` need no longer be on the host.

## State: new or changed owners

| State | Owner | Parent and name | Read by |
|---|---|---|---|
| work directory of a baremetal server | `hostserver/process.Engine`, its only writer | the server: `<project>__<name>/` in the engine's directory | the server's own program |

No table, column, key or config changes. `run.prepare` is part of the stored YAML.

## Interfaces changed

- [contract-manifest](../architecture/components.md#contract-manifest): `spec.run.prepare` of ModelService and
  TensorBoard. Optional, so every stored manifest stays valid.
- [contract-runtime-driver](../architecture/components.md#contract-runtime-driver): `folderserver.Spec.Prepare`.
  `hostserver.Engine` keeps its methods.

## Interactions with existing features

- [x] Project scoping: no new row or key; the directory's name has the project.
- [x] Deletion / cascade: the directory goes with the process, which a delete stops first.
- [x] Status machines: no new status or writer. `prepare` is part of `starting`.
- [x] Runtimes: all three. After a restart of Piper an install goes on and the server is taken over.
- [x] Retention: nothing is kept after the end.
- [x] Auth / roles: no change. Whoever may deploy can already run any command.
- [x] Storage backend: no change; the folder is there before `prepare` runs.
- [x] Remote Member: it is the Member's own driver.

## Conflicts with principles and ADRs

None. ADR 0003 holds: every tool name is text in a form. The second script builder that services would need is
avoided by moving the one there is.

## Alternatives

- **Change the commands only**, `uvx tensorboard` and a `sh -c` line for a service. Enough for TensorBoard, but
  it needs `uv` on the host, and a service's line would make its `.venv` in Piper's own directory. The
  directory is needed either way.
- **Keep the directory between starts**, so that a restart does not install again. Then a restart is no longer
  the same as a new start: a changed `requirements.txt` or a new Python on the host meets the old `.venv`.
  Notebooks keep theirs because their directory is the user's work.
- **Make a venv for every baremetal service**, as for a notebook. A notebook server is always Jupyter; a
  service can be any program.
- **Install in an init container** on k8s. What it installs is not in the filesystem of the service's container.
- **`prepare.steps[]`**, the notebook's form. A service has `run.command` as a step has, and `prepare`
  belongs beside it.

## Test plan

- Manifest: parse, the empty entry, and that the YAML is returned as stored, for both kinds.
- Script: order, a failing command stops, arguments with spaces, quotes, `$` and newlines arrive unchanged;
  `exec` makes the program the process that a stop reaches. The notebook tests pass unchanged.
- Engine contract test: the directory is empty at a start, gone after an exit, a stop and a recovery of a dead
  server; present after taking over a live one; still there when a start follows a stop at once.
- Drivers: stop during `prepare` leaves nothing running; a failing `prepare` is `failed` with its last line;
  on k8s a credential with a quote in it is a parameter and not script.
- Forms: vitest for the YAML on each runtime; Playwright starts a TensorBoard with a prepare line.
- Real runs before it is called done: on baremetal a scikit-learn model trained in a step's `.venv` and served
  from one, and a real TensorBoard; on docker an image with a `prepare`; on the test cluster the same service
  and a restart of a service without `prepare`.

## Rollout notes

- No migration. Services without `prepare` run as before, with one difference on baremetal: they start in their
  own empty directory and not in the one `piper server` was started in. A command that names a file relative to
  that directory needs the absolute path. The release notes say so.
- New services from the Custom template on baremetal need `python3` with `venv` on the host, which notebooks
  and Python steps need already.
- One change, in this order: the script moves; the engine's directory; the manifest field and drivers; the
  forms; guide and playbooks.
