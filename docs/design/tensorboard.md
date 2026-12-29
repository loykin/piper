# TensorBoard is not a model service

> Status: Implemented

## Problem

A TensorBoard is started as a ModelService. The two run in the same way and are for different
things:

| | Model service | TensorBoard |
|---|---|---|
| For | programs that ask for predictions | a person who looks at a training |
| Lives | as long as the model is in use | until the person has looked |
| Reads | a model | event files |

So Piper says something untrue in four places:

- the YAML is `kind: ModelService`, and the event files are its `spec.model`;
- the program gets the folder as `PIPER_MODEL_DIR`;
- the button on a run opens "Deploy Service", where the logs are picked under "Model Source";
- the Serving page lists it among the models, and an alert rule on `service.status`, meant for
  models, also fires when somebody closes a TensorBoard.

Others keep the two apart. Kubeflow has a kind of its own
([`Tensorboard`](https://pkg.go.dev/github.com/kubeflow/kubeflow/components/tensorboard-controller/api/v1alpha1),
`spec.logspath`) and a page of its own, beside KServe. Vertex AI has it under
[experiments](https://docs.cloud.google.com/vertex-ai/docs/experiments/tensorboard-training),
opened by a button on the training job. SageMaker has it as an
[application](https://docs.aws.amazon.com/sagemaker/latest/dg/debugger-htb-access-tb-data.html),
not an endpoint.

## Non-goals

- A second implementation of running a server. The `viewers` component had one, it did not work,
  and it was removed (`23f903c1`).
- TensorBoard knowledge in the server: it does not build the command
  ([ADR 0003](../decisions/0003-executor-knows-no-tools.md)).
- What only a model service needs: history, replacing a running one, `on_success.deploy`, events and
  alerts, an address outside the cluster, uploads as a source.
- Logs of a step that still runs. A step's outputs are stored when it ends.
- Several runs in one TensorBoard. It shows one artifact, which may hold several trainings.
- Closing an unused one by itself. The person deletes it, as on Kubeflow.

## Design

**A component of its own that shares the code that runs a server.** Notebooks and services already
stand like this to each other: each has its manifest, table, routes and page, and both use
`internal/hostserver`.

| Its own | Shared with serving |
|---|---|
| manifest, table, routes, page | the drivers: start, stop, observe, recover, log |
| names of runtime objects, so the same name is free in each | finding an artifact's folder and giving it to the workload (`internal/artifact`, `internal/access`) |
| manager: start, restart, delete | the browser proxy (`internal/tunnelproxy`) |

**The shared part.** The serving drivers start a program over a stored folder and know nothing of
models but the words. They move from `internal/serving/dispatch` and `internal/serving/servingdriver`
to `internal/folderserver`, and take a neutral `Spec` (project, name, folder and the name of the
variable that carries it, command, port, health path, options, driver) in place of a `ModelService`.
Each component makes its own instance at composition, with what keeps its servers apart. All of
these exist today as constants or constructor arguments:

| | serving, unchanged | tensorboard |
|---|---|---|
| k8s: workload label | `serving` | `tensorboard` |
| k8s: object names | `<project>--<name>` | `piper-tb-<project>--<name>` |
| k8s: access Secret | `piper-svc-<hash>-access` | `piper-tb-<hash>-access` |
| docker: engine's kind | `serving` | `tensorboard` |
| baremetal: directory in `data_dir` | `serving-processes/` | `tensorboard-processes/` |
| host ports | 20000-29999 | 30000-32767 |

An instance sees only servers with its own label or directory, so neither reports or adopts the
other's. The drivers ask nowhere which component they work for.

`artifact.Resolver` takes a `serving.ModelRef` and returns serving's error today. The artifact
reference and the error move to `internal/artifact`, so that tensorboard does not import serving.

**The manifest.**

```yaml
apiVersion: piper/v1
kind: TensorBoard
metadata: { name: train }
spec:
  logs:
    from_artifact: { pipeline: train, step: train, artifact: logs, run: <run id> }
  run:
    command: [tensorboard, --logdir=$PIPER_LOG_DIR, --host=0.0.0.0, --port=$PIPER_SERVICE_PORT]
  driver:
    k8s: { image: tensorflow/tensorflow:2.18.0, namespace: piper }
```

`options` and `driver` are the shared blocks; `service_template` and `ingress_template` are refused,
as for every kind but ModelService. The driver chooses the port. The command is visible text written
by the UI, as for every template.

**The manager** (`internal/tensorboard`) writes the row as `starting`, starts the server and lets the
driver report the rest. A name in use answers 409. Restart stops it and starts the stored YAML with
the run it was started from. Delete stops it and removes its log and row.

**UI.** *TensorBoard* in the sidebar's Pipelines group, after Experiments: a list with Open, Restart
and Delete, and a panel with the log. The TensorBoard button on a run opens "Start TensorBoard" with
the name and the logs filled in. The artifact picker, runtime fields, command and environment move
out of `DeployForm` and both forms are made of them; neither form knows the other. The TensorBoard
template leaves the Serving form, and `?template=` its address.

**Order.** First the move to `internal/folderserver`, with serving's behavior and object names
unchanged; its suites prove it. Then the component.

## Tree nodes changed

- L1: a new node [tensorboard](../architecture/components.md#tensorboard); [serving](../architecture/components.md#serving) (the drivers it
  uses now live in `internal/folderserver`), [storage](../architecture/components.md#storage) (the
  artifact reference), [retention-deletion](../architecture/components.md#retention-deletion) (runs
  in use, project delete), [ui](../architecture/components.md#ui), and the contracts below.
- L2: [serving](../playbooks/backend/serving.md) hands "Drivers" to
  [runtime-drivers](../playbooks/backend/runtime-drivers.md);
  [manifests](../playbooks/backend/manifests.md) gets the kind,
  [deletion](../playbooks/backend/deletion.md) the table; README "Model serving".

## State: new or changed owners

- Table `tensorboards` (project, name, run, artifact, status, reason, endpoint, namespace, yaml,
  creator, times), key `(project_id, name)`, `ON DELETE CASCADE` from `projects`. Owner:
  `tensorboard`. Status is written by its sink alone. Run lifecycle reads it for the runs in use.
- Runtime objects, processes and `tensorboard-processes/`: owned by `tensorboard` through its driver
  instance.
- `services` and `service_history` do not change.

## Interfaces changed

- [contract-manifest](../architecture/components.md#contract-manifest): the kind `TensorBoard`.
- [contract-rest](../architecture/components.md#contract-rest): `GET`, `POST /tensorboards`; `GET`,
  `DELETE /tensorboards/{name}`; `POST …/restart`; `GET …/logs` and `…/logs/stream`; the browser
  route `/projects/{p}/tensorboards/{name}/proxy/…`, shaped like a notebook's.
- [contract-runtime-driver](../architecture/components.md#contract-runtime-driver): the serving driver
  interface becomes `folderserver.Driver`, used by two managers.
- [contract-workload-proxy](../architecture/components.md#contract-workload-proxy): one more user.
- [contract-db](../architecture/components.md#contract-db): the table.

## Interactions with existing features

- [x] Project scoping: key and routes as for services; another project's name → 404.
- [x] Deletion / cascade: project delete stops them, then the row goes with the project. Retention
  keeps a run that a TensorBoard shows, because a restart reads it again, as for services.
- [x] Status machines: one new machine with services' states, moved only by driver reports and a
  failed start.
- [x] Runtimes: baremetal, docker and k8s, and recovery, through the shared drivers. On baremetal
  the form's `run.prepare` installs it ([service-prepare](service-prepare.md)).
- [x] Retention: none of its own. The row lives until it is deleted.
- [x] Auth / roles: member starts, restarts and deletes; viewer lists, reads the log and opens, as
  for services today. Nothing new for a workload.
- [x] Storage backend: unchanged, `internal/access` plans the folder.
- [x] Remote Member: project routes, served by the owner and relayed as the others are.

## Conflicts with principles and ADRs

- [ADR 0003](../decisions/0003-executor-knows-no-tools.md): kept. The server knows the kind's name
  and no command, image or flag of the tool.
- Overview §9 item 5: the difference is in each component and in the values its driver instance is
  made with. No shared path has a case for either.
- P5: the old way leaves in the same change (template, `?template=`, the old driver packages).
- [ADR 0008](../decisions/0008-no-pre-release-compatibility.md): v0.0.1 is released, and this is the
  first schema change after it. The ADR leaves that case to a new one. It is
  [ADR 0014](../decisions/0014-schema-changes-are-new-migration-files.md): *after
  a release the schema changes by a new migration file, and a released file is not edited.* Here
  `00002` creates the table and touches no other.

## Alternatives

- **Leave it in Serving.** The first advice given, because the lifecycle is the same. That is a
  reason to share the driver, not to call logs a model.
- **A `kind` column on `services`** (the first version of this document). Less code, but it merges
  the two and then tells them apart again: a filter on every list, a second meaning for
  `/services/predict/`, one set of names for both, and history and alerts that a TensorBoard has no
  use for.
- **A copy of the drivers.** Two places to fix each fault; services and notebooks have shown it.
- **One manager for both.** Half of serving's is replacing, history and events. What is left is
  short, and notebooks have their own too.
- **A general kind** (`Viewer`, as in Kubeflow Pipelines). It would serve tools nobody asked for, and
  "viewer" is already a role.
- **Let the server write the command**, so that the YAML has only `logspath`, as Kubeflow does.
  Shorter for the user, but the server then follows the tool's flags and image.

## Test plan

- The move: the serving suites on every runtime pass, with object names, labels and directory
  unchanged.
- Two instances side by side, on each runtime: a service and a TensorBoard of the same name in one
  project start, are reported, stop and recover without touching each other.
- Repository tests, SQLite and Postgres; a database made by v0.0.1 opens.
- Manifest: each kind refuses the other's fields. The route, role and project boundary contracts
  cover the new routes.
- Retention keeps a run in use; project delete leaves no row, process or object.
- Playwright: button → form → list; Serving does not show it.
- By hand on baremetal, docker and k8s with real event files: the curves are drawn. On docker and
  baremetal this has never been done.

## Rollout notes

The migration runs at start. A service deployed before keeps running, because its object names do not
change. A TensorBoard that was started from the template stays a ModelService, which its YAML says it
is; delete it and start it from the run.
