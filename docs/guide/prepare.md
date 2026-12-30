# Prepare a step, a notebook or a service

> Files: [`prepare.yaml`](../../examples/guide/prepare.yaml),
> [`prepare-reuse.yaml`](../../examples/guide/prepare-reuse.yaml),
> [`prepare-notebook.yaml`](../../examples/guide/prepare-notebook.yaml),
> [`prepare-service.yaml`](../../examples/guide/prepare-service.yaml)

## A step

`run.prepare` lists commands that run before `run.command`:

```yaml
      run:
        prepare:
          - ["python3", "-m", "venv", ".venv"]
          - [".venv/bin/python", "-m", "pip", "install", "-q", "pyyaml"]
        command: [".venv/bin/python", "-c", "import yaml; print('ready', yaml.__version__)"]
```

- They run in order, in the step's work directory, with the environment of
  `run.command`. Their output is in the step's log.
- When one fails, the step fails with `prepare[1] failed` and the command does not run.
- Each entry is a program and its arguments. For a shell line, write
  `["sh", "-c", "the line"]`.
- A work directory is new for every attempt, so `prepare` runs each time, unless the
  step [reuses](#reuse-what-prepare-made) what it made.

It is the same on every runtime. What differs is where packages come from:

| Runtime | Packages |
|---|---|
| Bare metal | The host's. Make a `.venv` as above, so that steps do not share packages. The editor's Python and Notebook tasks have these lines already, with reuse on. |
| Docker, Kubernetes | The image's. Prefer an image that has them. Use `prepare` for a few more. |

In the editor these are the **Prepare** lines of a task; the `pip` and `uv` buttons
add the lines that install from `requirements.txt` and `pyproject.toml`.

### Reuse what prepare made

On bare metal, installing packages for every run takes time and disk. With
`reuse_prepare`, a step installs into `$PIPER_PREPARED_DIR`, and a later step that would
make the same uses it again:

```yaml
      run:
        reuse_prepare: true
        prepare:
          - ["sh", "-c", 'python3 -m venv "$PIPER_PREPARED_DIR"/.venv']
          - ["sh", "-c", '"$PIPER_PREPARED_DIR"/.venv/bin/python -m pip install -q pyyaml==6.0.3']
        command: ["sh", "-c", '"$PIPER_PREPARED_DIR"/.venv/bin/python -c "import yaml; print(yaml.__version__)"']
```

- `prepare` runs again when something it names changed: a line, a file such as
  `requirements.txt` and the files that one names, a directory of the source (`.` with
  `pip install .`), a variable's value, a program such as `python3`, or the step's `env`.
- It does not see what is not named. `pip install numpy` keeps the version it first
  got: write the version to get another. With pyenv, `python3` is always the same small
  program: write `python3.12`.
- Of steps that start together, one runs `prepare` and the others wait. The log says so,
  and says `prepare skipped` when a step used what was there.
- Steps share the directory while they run, so `command` must not change it. What
  `prepare` writes elsewhere is not there when it is skipped.
- Only steps of the same project share. The server deletes a directory that no step used
  for 7 days (`runtime.baremetal.prepared_ttl`, `0s` for never), and all of a project
  with the project.
- On Docker and Kubernetes nothing is kept: the same YAML works, and `prepare` runs
  every time.

In the editor this is **Reuse the Prepared Environment**. Turning it on or off also moves
the `.venv` in the lines.

## A notebook

A notebook has the same list as `spec.prepare.steps`. In the form it is
**Prepare Commands**, one shell line each.

```yaml
  prepare:
    steps:
      - type: command
        command: [".venv/bin/python", "-m", "pip", "install", "-q", "pyyaml"]
      - type: command
        command: ["sh", "-c", "echo prepared in $PWD on $(uname) > prepared.txt"]
```

- The commands run at every start, in the notebook's folder, before Jupyter. The
  notebook is `starting` until they are done, and its log shows them.
- When one fails, the notebook does not start. On bare metal and Docker its reason is
  the last line of the log. Kubernetes starts the container again.
- On bare metal, Piper first makes `.venv` in the notebook's folder with JupyterLab in
  it. Install into that one, as above. `driver.process.env` names another venv, or
  `conda:<name>`.
- On Docker and Kubernetes write `["pip", "install", "-q", "pyyaml"]`: the image has
  its own Python. What is installed outside the notebook's folder is gone after a
  restart, which is why the commands run every time.

## A service or a TensorBoard

Both have the list of a step, `run.prepare`:

```yaml
  run:
    prepare:
      - ["python3", "-m", "venv", ".venv"]
      - [".venv/bin/python", "-m", "pip", "install", "-q", "--disable-pip-version-check", "-r", "$PIPER_MODEL_DIR/requirements.txt"]
    command: [".venv/bin/python", "$PIPER_MODEL_DIR/serve.py"]
```

- The commands run at every start, a restart included, with the environment of
  `run.command`. `$PIPER_MODEL_DIR` (`$PIPER_LOG_DIR` for a TensorBoard) is the folder
  with the files. Here the step that trained the model wrote its `requirements.txt`
  beside it, so the service gets the versions the model was trained with.
- When one fails, the service fails and its reason is the last line of the log.
  Kubernetes starts the container again.
- The server must answer within 10 minutes of the start, `prepare` included.
- On bare metal the commands and the program run in a directory of their own, new at
  every start and deleted at the end. Write an absolute path for a file of the host.
- On Docker and Kubernetes prefer an image that has the packages: there every start
  downloads them again. `prepare` needs a shell in the image.

In the forms this is **Prepare**, one shell line each. On bare metal the Custom template
and the TensorBoard form have the `.venv` lines already; the **pip** button adds the line
for the model's `requirements.txt`. The programs of the other templates must be on the
host.
