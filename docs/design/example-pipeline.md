# An example to start from

> Status: Implemented

## Problem

A new installation opens on empty pages. `examples/` holds YAML for people who read
the repository, and most of it needs a volume, a git repository or S3. Nothing in the
product shows the way from a template to a run to a served model.

Airflow loads example DAGs by default (`load_examples`) and advises turning them off in
production. Kubeflow Pipelines has shipped runnable samples in its UI.

## Non-goals

- No example service. A service needs a run, and deploying the run's model is the step
  the example is there to teach.
- No config key and no "example" flag. Once added it is an ordinary template, edited and
  deleted like any other.
- No example notebook. It would need a volume and, on k8s, a running pod to fill it.

## Design

**The example.** One template, `example-house-price`, whose commands hold all of its
code, so it needs no volume, repository, package or credential:

1. `prepare` writes a small CSV and hands it on as the output `data`.
2. `train` reads it, fits a price per square meter, and outputs `model`: a folder with
   `model.json` and the `serve.py` that serves it.

Only the driver differs by runtime, filled in as for a new template
(`environmentDefaults`): `python:3.12-slim` on docker and k8s, the host's `python3` on
baremetal. The same YAML ran, deployed and answered a prediction on baremetal and docker
(2026-12-25).

**The way through it.** Run the template → open the run → Deploy on its `model` artifact
([project-files](project-files.md)) → Create. The deploy form's Custom command becomes
`python3 $PIPER_MODEL_DIR/serve.py`, on port 8000, which is what the example serves on.
Today's default, `python serve.py`, names a file no model folder is searched for.

**When it is added.** Someone decides, once, where the project starts:

- the first account screen and New Project have a checkbox, "Add an Example Pipeline",
  on by default;
- the Templates page has "Add Example" beside New Template until the project has it, for
  existing projects, for whoever said no,
  for trusted mode, and for unattended installs.

All three submit the same YAML through `POST /pipeline-templates`; the server does not
know it is an example. If adding it fails, the account or project still stands and the
Templates page still offers it. On a Home with no project yet, the first account screen
adds nothing and New Project asks.

## Tree nodes changed

- [ui](../architecture/components.md#ui): the example, the two checkboxes, the
  Templates page, and the Custom command.

## State: new or changed owners

None.

## Interfaces changed

None.

## Interactions with existing features

- Project scoping, deletion, retention: those of any template.
- Status machines: none touched.
- Runtimes: all three; docker and k8s must be able to pull the image.
- Auth / roles: member, as for any template.
- Storage backend: any; the template has no snapshot.
- Remote Member: submitted to the project's owner, with that Member's runtime.

## Conflicts with principles and ADRs

None. The tool knowledge is visible template text
([ADR 0003](../decisions/0003-executor-knows-no-tools.md)).

## Alternatives

- **A config key, as in Airflow.** It is decided where the user cannot see it, and takes
  server code that has to know whether it already ran.
- **Always add it.** Every project of a team would start with something to delete.
- **A documentation page only.** That is today.

## Test plan

- Vitest: the example has no draft problems on any runtime and opens in Design.
- Golden e2e on each runtime: the same file is submitted, run, deployed, and answers.
- Playwright: checkbox on and off, and Add Example on the Templates page.

## Rollout notes

Existing projects get nothing by themselves; the Templates page offers it.
