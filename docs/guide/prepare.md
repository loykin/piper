# Prepare a step or a notebook

> Files: [`prepare.yaml`](../../examples/guide/prepare.yaml),
> [`prepare-notebook.yaml`](../../examples/guide/prepare-notebook.yaml)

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
- A work directory is new for every attempt, so `prepare` runs each time.

It is the same on every runtime. What differs is where packages come from:

| Runtime | Packages |
|---|---|
| Bare metal | The host's. Make a `.venv` as above, so that steps do not share packages. The editor's Python and Notebook tasks have these lines already. |
| Docker, Kubernetes | The image's. Prefer an image that has them. Use `prepare` for a few more. |

In the editor these are the **Prepare** lines of a task; the `pip` and `uv` buttons
add the lines that install from `requirements.txt` and `pyproject.toml`.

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

## A service

A service has no `prepare`. Its image has what the server needs. On bare metal, its
`run.command` can be a shell line that starts from an environment on the host.
