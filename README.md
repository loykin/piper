# <img src="frontend/public/favicon.svg" alt="" width="32" height="32"> Piper

Piper is a lightweight ML platform: pipelines, notebooks and model services, from
the first run to a served model. It is one Go binary with the web UI inside, and
it runs the work itself on bare metal, Docker or Kubernetes.

![A pipeline run with its steps, parameters, metrics and artifacts](docs/assets/run.png)

Piper is intended for teams that have outgrown cron jobs and CI scripts but do
not need a full platform such as Kubeflow.

## What Piper provides

- **Pipelines**: steps with dependencies, retries and parallel branches, written in
  a visual editor or as YAML; versioned templates, schedules and runs with their
  logs, metrics, parameters and artifacts; experiments that compare runs
- **Notebooks**: JupyterLab servers with volumes that stay, whose files a
  pipeline can run
- **Model serving**: a run's model or an uploaded one as a long-running service, by
  hand or after every successful run
- **AI agents**: an MCP endpoint per project, through which agents read notebooks
  and run code under the project's execution policy
  ([Connect an AI agent](#connect-an-ai-agent-mcp))
- **Storage**: a built-in store or an S3-compatible one, with a file browser
- **Projects**: members and roles, credentials, alerts to Slack or a webhook, and
  export of runs to MLflow
- **Several places, one UI**: a Home runs the UI, and Members on other clusters or
  hosts run the work ([Several runtimes](#several-runtimes-home-and-members))
- **Go API** to embed Piper in another program

Piper is not a feature store, distributed training framework, Kubernetes
scheduler, or full model-governance platform.

## Quick start

An installation runs its work in one place. Pick it, and go on with
[First steps](#first-steps). Each keeps its data in `piper-data`, or in a volume on
Kubernetes.

### Bare metal

The work runs as processes on this computer, with the programs it has. On an Apple
Silicon Mac:

```bash
curl -L https://github.com/loykin/piper/releases/latest/download/piper_darwin_arm64.tar.gz | tar xz
./piper server
```

Every [release](https://github.com/loykin/piper/releases) has such an archive for Linux
and macOS: `piper_<linux|darwin>_<amd64|arm64>.tar.gz`. The example needs `python3`.

### Docker

The work runs in containers, and Piper beside them on the host. On **Linux**, as a user
who can use Docker (`arm64` for an ARM computer):

```bash
curl -L https://github.com/loykin/piper/releases/latest/download/piper_linux_amd64.tar.gz | tar xz
PIPER_RUNTIME_TYPE=docker PIPER_RUNTIME_WORKLOAD_URL=http://172.17.0.1:8081 ./piper server
```

On an Apple Silicon **Mac** with Docker Desktop, the steps need the Linux program too, as
`piper-arm64` beside the other:

```bash
curl -L https://github.com/loykin/piper/releases/latest/download/piper_darwin_arm64.tar.gz | tar xz
curl -L https://github.com/loykin/piper/releases/latest/download/piper_linux_arm64.tar.gz | tar xzO piper > piper-arm64
chmod +x piper-arm64
PIPER_RUNTIME_TYPE=docker PIPER_RUNTIME_WORKLOAD_URL=http://host.docker.internal:8081 ./piper server
```

The URL is where containers find Piper's store. To run Piper itself in a container on a
Linux server, see [Docker deployment](#docker-deployment).

### Kubernetes

The work runs as Jobs, StatefulSets and Deployments in the namespace `piper`, and so does
Piper. The cluster needs a default StorageClass, and this computer `kubectl` and `git`:

```bash
kubectl apply -k https://github.com/loykin/piper//deploy/k8s
kubectl -n piper rollout status deployment/piper-server
kubectl -n piper port-forward service/piper-server 8080:8080
```

`kubectl delete namespace piper` removes it with all its data. For an installation you
keep, see [Kubernetes deployment](#kubernetes-deployment).

### First steps

Open <http://localhost:8080>. On the first visit, Piper asks you to create the
initial system administrator and offers to add an example pipeline. To see the
whole way once: run `example-house-price` from Templates, open the run, choose
Deploy on its `model` artifact, and deploy the service. **Open** on the service
calls the model. On Docker and Kubernetes the first run waits for the image
`python:3.12-slim`.

![The example pipeline in the editor](docs/assets/editor.png)

![The model of a run, deployed as a service](docs/assets/service.png)

## Other ways to run it

### Build and run from this repository

Requirements:

- Go 1.26 or newer
- Node.js 24
- pnpm

```bash
pnpm --dir frontend install
make build
./bin/piper server
```

The checked-in [`config/piper.yaml`](config/piper.yaml) configures a
single-node bare-metal runtime. The server:

- reads `./config/piper.yaml`
- listens on `:8080` (UI and API) and `:8081` (workload listener: `/store`,
  `/metrics`, `/health`)
- stores SQLite data and local artifacts under `./piper-data`
- generates authentication and credential-encryption keys in
  `./piper-data/.server-secrets.yaml`
- reuses those keys on subsequent starts

Stop the server with `Ctrl+C`. Back up `control.db`, `execution.db` and
`.server-secrets.yaml` together.

### Run a pipeline directly

`piper run` executes a pipeline directly against the configured
`runtime.type`, using the same queue and execution path as a deployed server.

```bash
./bin/piper parse examples/basics/simple.yaml
./bin/piper run examples/basics/simple.yaml
```

### Install with Go

```bash
go install github.com/loykin/piper/cmd/piper@latest
```

This builds the API/CLI only — `/ui/` responds 503 ("UI not built into this
binary"). The admin UI is embedded in the binaries of a release, in the container
images and in what `make build` builds, which runs the frontend build first;
see [Development](#development) to build it yourself.

`runtime.type` is required for a standalone server (only a Home that
delegates every project to remote Members leaves it empty) — there is no
config file needed for a quick trial, but the runtime must be named through
the environment when no file is present:

```yaml
# pipeline.yaml
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: hello
spec:
  steps:
    - name: hello
      run:
        command: ["echo", "hello from piper"]
```

```bash
PIPER_RUNTIME_TYPE=baremetal piper run pipeline.yaml
```

For a persistent server, create `./config/piper.yaml` or copy the repository
sample before running `piper server`. Piper never searches a home directory for
configuration.

## Architecture

![A Home with the UI, users and routing; below it a Local Member in the same process and Remote Members that dial in, each with its own runtime, database and artifact store](docs/assets/architecture.svg)

A plain installation is a Home with its Local Member, in one process.

The server drives its one configured runtime itself: a process supervisor, the
Docker daemon or the Kubernetes API. `server.http_addr` serves the HTTP API and the
UI only. A second listener, `runtime.workload_addr` (default `:8081`), serves only
what workloads and scrapers call: `/store` (Docker and Kubernetes), `/metrics` and
`/health`. `runtime.workload_url` points at it, so the address a workload is given
carries no `/api`. Workloads open no other connection to the server.

### Several runtimes: Home and Members

An installation drives one runtime. To use several from one UI, connect other
installations to it as Remote Members.

Each project belongs to one Member, chosen when the project is created, and runs
there. A Member needs only an outbound connection to the Home. The tunnel is TLS
with no certificate to create, and a Member enrolls with a token from
`piper member token` that never crosses the wire. See
[Add a Member](deploy/k8s-member/README.md) for the steps,
[Install a Home alone](deploy/k8s-home/README.md) for one that runs nothing itself, and
[docs/design/federation.md](docs/design/federation.md) for how it works.

## Configuration

The default path is project-relative:

```text
./config/piper.yaml
```

Use another file explicitly when needed:

```bash
piper --config ./config/piper.yaml config validate
piper --config ./config/piper.yaml config show
piper --config ./config/piper.yaml server
```

Environment variables override file values. Names are derived from YAML paths:

```text
server.http_addr              → PIPER_SERVER_HTTP_ADDR
runtime.workload_addr         → PIPER_RUNTIME_WORKLOAD_ADDR
server.auth_signing_key       → PIPER_SERVER_AUTH_SIGNING_KEY
server.secret_encryption_key  → PIPER_SERVER_SECRET_ENCRYPTION_KEY
storage.url                   → PIPER_STORAGE_URL
runtime.type                  → PIPER_RUNTIME_TYPE
```

`config show` redacts secrets. `config validate` checks the effective
server configuration.

### Server settings

The full commented reference is
[`config/piper.yaml`](config/piper.yaml). A minimal single-node server is:

```yaml
version: 4

server:
  http_addr: ":8080"
  data_dir: ./piper-data
  db:
    control:
      driver: sqlite
      path: ./piper-data/control.db
    execution:
      driver: sqlite
      path: ./piper-data/execution.db

runtime:
  type: baremetal
  baremetal:
    meta_dir: ./piper-data/pipeline-meta
    concurrency: 4
```

`server.db` has one block per plane: `control` (users, memberships, the
project directory, federation) and `execution` (runs, notebooks and the rest
of the project data). Each takes `driver` (`sqlite` or `postgres`), `path`
for SQLite (default `<data_dir>/control.db` and `<data_dir>/execution.db`)
and `dsn` for PostgreSQL. Both blocks may name the same PostgreSQL database;
each plane keeps its own migration table. A Member (`deployment.mode:
member`) opens only `server.db.execution` and rejects `server.db.control`.

Address, TLS, database, runtime, concurrency, retention
([guide](docs/guide/retention.md)), and scheduling belong in
configuration. The `server` command intentionally has no operational flags.

If `server.auth_signing_key`, `server.secret_encryption_key`,
`server.workload_key` or `server.metrics_token` are omitted, Piper generates
them in `server.data_dir/.server-secrets.yaml` with owner-only permissions.
Explicit configuration or environment values take precedence. The workload key
signs the per-project tokens docker containers and k8s pods present to the
`/store` artifact endpoint; it never leaves the server and is generated in
every mode, trusted mode included. The metrics token is the only bearer token
`/metrics` accepts, on both listeners; no session is accepted there.

For production:

- keep generated keys on persistent storage or inject them from a secret manager
- give a Prometheus scraper `server.metrics_token` (set it explicitly, or read
  the generated one); rotating `server.workload_key` invalidates every project
  token, which is the remedy after a suspected leak
- terminate TLS at Piper or a trusted ingress/reverse proxy
- back up the database, artifact storage, and encryption keys together
- use PostgreSQL and an appropriate availability design before adding server
  replicas

### Outbound URLs

Users enter URLs the server calls: webhook and Slack alert destinations
(notification credentials) and MLflow tracking URIs. By default Piper calls
only `https` URLs on public addresses; loopback, private, link-local and
multicast addresses and `localhost` names are refused when the URL is saved
and again at every connection. To reach an in-house webhook or a
self-hosted MLflow server, exempt it:

```yaml
outbound:
  allow_http: false          # also allow http:// URLs
  trusted_hosts: [mlflow.internal]
  trusted_cidrs: [10.0.0.0/8]
```

`trusted_hosts` are exact host names allowed to resolve to non-public
addresses; `trusted_cidrs` are non-public address ranges allowed. Neither
restricts public destinations. A refused URL's error names the key to set.
`outbound` is an execution-plane key: on a Member it is set in the Member's
own configuration.

### Runtime settings

`runtime.type` selects exactly one execution backend for pipeline, notebook,
and serving workloads. Pick one:

Project isolation differs by runtime. Bare metal has **none**: every
workload runs as the Piper server's OS user and can read any project's data
and the server's files, so use it for a single trusted team. On Docker and
Kubernetes a workload reaches only its own project's data. That is not isolation
against hostile users
([trust boundary per runtime](docs/architecture/overview.md#33-trust-boundary-per-runtime)).

```yaml
# Bare metal — subprocesses on the Piper host.
runtime:
  type: baremetal
  baremetal:
    meta_dir: ./piper-data/pipeline-meta
    concurrency: 4

# Docker — containers on the Piper host.
runtime:
  type: docker
  # Required: containers reach the artifact store through this URL's /store,
  # on the workload listener (workload_addr, default :8081).
  workload_url: http://host.docker.internal:8081
  docker:
    network: bridge
    concurrency: 4

# Kubernetes — Pipeline runs as Jobs, Notebook as StatefulSets, Serving as
# Deployments, all in the configured namespaces.
runtime:
  type: k8s
  namespaces: [piper]
  kubeconfig: ""     # required only outside the cluster
  in_cluster: true
  # Required: pods reach the artifact store through this private URL's /store,
  # on the workload listener (the piper-workload Service in deploy/k8s).
  workload_url: http://piper-workload.piper.svc.cluster.local:8081
```

Rules:

- workload images, namespaces, resources, and Pod templates belong to
  submitted Pipeline, Notebook, or ModelService manifests, not to
  `runtime.*` — `runtime.namespaces` (k8s) is an allowlist, not a workload
  default
- a Docker step runs the `piper` binary, mounted into its container, so that has to be
  a Linux one. On macOS, Piper takes `piper-<arm64|amd64>` beside its own binary, which
  `make build-linux-native` makes in `bin/`, or the file `PIPER_DOCKER_AGENT_BINARY` names;
  without it the server does not start

`placement.runtime` in a Pipeline, Notebook or ModelService manifest may be left
empty or match `runtime.type`; any other value is refused.

## Pipeline manifests

```yaml
apiVersion: piper/v1
kind: Pipeline

metadata:
  name: training

spec:
  defaults:
    driver:
      placement:
        runtime: k8s
      k8s:
        image: python:3.12-slim
        namespace: piper

  steps:
    - name: extract
      run:
        command: ["sh", "-c", "echo data > $PIPER_OUTPUT_DIR/data.txt"]
      outputs:
        - name: raw
          path: data.txt

    - name: train
      depends_on: [extract]
      run:
        command: ["python", "train.py"]
      inputs:
        - name: raw
          from: extract/raw
      outputs:
        - name: model
          path: model
      driver:
        k8s:
          resources:
            cpu: "4"
            memory: "16Gi"
            gpu: "1"
```

`driver.placement.runtime` is optional and, if set, must match this
installation's configured `runtime.type` — Piper does not route a run across
multiple runtimes. Pipeline defaults may set placement for the entire run;
individual steps may override it (to the same runtime only).

Piper injects `PIPER_*` environment variables into every step, such as
`PIPER_OUTPUT_DIR` (this step's output directory), `PIPER_INPUT_DIR`,
`PIPER_RUN_ID` and `PIPER_STEP_NAME`. Each input is in a folder of its own name:
the input `raw` is under `$PIPER_INPUT_DIR/raw`. A parameter reaches
the step as `PIPER_PARAM_<name>` (`$PIPER_PARAM_epochs`; a list or object as JSON), and all of them are in
the YAML file `PIPER_PARAMS_FILE` names. **Run** on a template asks for values to
use in that run instead; each goes to every step. An integer keeps every digit up to
64 bits; a longer one has to be a text. The full list is the
[step contract](docs/playbooks/backend/pipelines.md#step-contract).

More examples are available under [`examples`](examples).

### Prepare a step or a notebook

Commands in `run.prepare` run before `run.command`, for example to install packages;
a notebook has `spec.prepare`. On Kubernetes, `driver.k8s.pod_template` gives a pod
volumes, init containers, node selectors and sidecars, and `runtime.pod_template` in the
configuration sets what all pods share. See the guides on
[prepare](docs/guide/prepare.md) and [pod_template](docs/guide/pod-template.md).

### Step metrics

A step reports numbers (accuracy, loss, row counts) in one of two ways.

**Final metrics file.** Write a flat JSON object of metric name → number to
`$PIPER_OUTPUT_DIR/.metrics.json`:

```python
import json
import os

metrics = {"accuracy": 0.94, "loss": 0.31}
with open(os.path.join(os.environ["PIPER_OUTPUT_DIR"], ".metrics.json"), "w") as f:
    json.dump(metrics, f)
```

- Piper reads the file once, after the step's command exits with status 0.
  A failed step's file is ignored.
- Every value must be a JSON number. If the file is not a flat object of
  numbers (a string, boolean, nested object or list anywhere), or is empty,
  Piper ignores the whole file and logs a warning on the server.
- A step with `run.source: git` or `run.path` runs in its fetched source
  directory; a relative `.metrics.json` written there is read when
  `$PIPER_OUTPUT_DIR` has none.
- Each key becomes one metric point of this run and step, stamped with the
  time Piper stored it. Piper sets no size or key-count limit; keep the
  file small.

**Log lines.** Each line on stdout or stderr of the form
`PIPER_METRIC <name>=<number>` (for example
`print(f"PIPER_METRIC loss={loss}", flush=True)`) becomes a point, stamped with
the time it was printed.

- Piper reads the lines from the step's stored log when the step ends, failed
  steps included. While the step runs they are only in its log.
- `NaN` and infinite values are not recorded; the line stays in the step's log.
- A step whose log was not stored has none of them, for example one whose
  container was killed for using too much memory.

Both go to the run's metrics (`GET /api/projects/{project_id}/runs/{id}/metrics`,
stored in the configured metrics backend). The Experiments page compares the
runs of an experiment by them, one column per step and name, using the last
value; its charts also draw a name printed more than once, such as a loss per epoch,
as a curve. **Edit Charts** there adds, changes, moves and resizes charts, with the
metric or parameter of each axis or several metrics in one bar, for everybody in the
project. It also draws a CSV file that every run kept, by category, over time or as a
histogram, and puts pictures, Markdown and notebook figures side by side
([tables](docs/guide/tables.md)). `spec.metrics` gives metrics a label, a unit and the end that is good
([metrics](docs/guide/metrics.md)). Metric Alert Rules match them when they are recorded, so for both ways a
rule fires when the step ends. MLflow export
does not send metrics: it exports a run's params, tags and status.

### Secrets and alerts

Do not write a secret into a manifest: every member of the project can read it.
Create a credential and name it in `options.env`
([secrets](docs/guide/secrets.md)). Slack or a webhook can tell you of a failed run or
a metric out of range ([alerts](docs/guide/alerts.md)).

## Artifact storage

Artifact storage is independent of execution mode.

With no explicit `storage.url`, Piper uses its built-in file store under
`server.data_dir` (`./piper-outputs` when the config does not set it; the
checked-in config sets `./piper-data`). Baremetal steps use the server's own
store directly. Docker containers and Kubernetes pods, whatever the backend,
reach the server's `/store` endpoint on its workload listener
(`runtime.workload_addr`) at `runtime.workload_url` with a token
that admits only their own project's keys, and transfer artifacts over HTTP;
they never see the store's own credentials. The exact rules are in the
[storage playbook](docs/playbooks/backend/storage.md#configuration-and-reachability).

For larger distributed or production deployments, configure an S3-compatible
backend:

```yaml
storage:
  url: "s3://piper-artifacts?region=us-east-1"
```

Give the keys in environment variables: `AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`, or the whole URL with its keys in `PIPER_STORAGE_URL`.
Do not commit them. Without any, S3 is opened with the role of the machine or service account Piper runs under (EC2
instance profile, EKS IRSA).

An artifact's key is
`projects/<project>/runs/<pipeline>/<run>/<step>/<artifact>/...`.

S3 is recommended when:

- artifacts must outlive a server volume or outgrow it
- multiple control-plane instances share storage

To move to S3 later, stop Piper, copy the content of `store/` under
`server.data_dir` to the bucket (`aws s3 sync <data_dir>/store s3://<bucket>`),
set `storage.url` and start it again. Paths and keys are the same, and the
database holds no store address. On Kubernetes, follow
[the steps with a copy Job](deploy/k8s/README.md#move-from-the-built-in-store-to-s3).

## Model serving

A ModelService can deploy an artifact produced by a pipeline:

```yaml
apiVersion: piper/v1
kind: ModelService

metadata:
  name: fraud-detector

spec:
  model:
    from_artifact:
      pipeline: training
      step: train
      artifact: model
      run: latest

  run:
    command:
      - tritonserver
      - --model-repository=$PIPER_MODEL_DIR
      - --http-port=$PIPER_SERVICE_PORT
    port: 8000
    health_path: /v2/health/ready

  driver:
    placement:
      runtime: k8s
    k8s:
      image: nvcr.io/nvidia/tritonserver:24.01-py3
      namespace: piper
      replicas: 1
      resources:
        cpu: "2"
        memory: "8Gi"
        gpu: "1"
```

A service's process gets `PIPER_MODEL_DIR`, `PIPER_SERVICE_NAME` and
`PIPER_SERVICE_PORT`. Piper expands them in command arguments, written
`$NAME`, `${NAME}` or `$(NAME)`.

`spec.run.prepare` lists commands that run before it, for example to install the
model's packages ([guide](docs/guide/prepare.md#a-service-or-a-tensorboard)). On bare
metal both run in a directory of the service's own, new at every start.

The process must listen on `PIPER_SERVICE_PORT`. `spec.run.port` is optional:

- Without it Piper chooses. On bare metal and Docker that is a free port of
  20000-29999, which can differ after a restart of the service; on Kubernetes,
  where every service has its own address, it is 8000.
- Write it when the program has a fixed port, or when something on the host
  calls `127.0.0.1:<port>` directly. On bare metal and Docker a deploy is refused
  when another service has that port. Keep it out of `notebook.port_range`.

A service is `running` once `health_path` answers. On Kubernetes that means a
2xx or 3xx answer; without `health_path`, or with `/`, an open port is enough.

Both model sources give the serving process a folder with the model's files at
`$PIPER_MODEL_DIR`. The files of an artifact are what the step wrote to that
output's `path`; the name of the artifact is not part of the folder:

- a bare-metal serving process receives the folder on the host
- a Docker serving container gets it bind-mounted read-only at `/piper/model`
- a Kubernetes serving Pod fetches it with an init container and mounts it at
  `/piper/model`

To look at a run's results, **Preview** on the run page shows an HTML report (one
file, with its scripts and pictures inside), an image, a CSV or TSV table, or
text. An artifact with event files has a **TensorBoard** button: it opens
the start form with the run's files chosen. Start it, and press **Open** on the
TensorBoard page once it runs; on bare metal every start installs `tensorboard` from
the package index first. It is not a service and runs until you delete it.

A bare-metal serving process is not a child that dies with the server: it
keeps running, and keeps its port, after `piper server` exits. The next
`piper server` start with the same `server.data_dir` adopts it again from the
PID files in `<server.data_dir>/serving-processes/` and shows it as running
once it answers. One that ended meanwhile, with the host or with the container
Piper runs in, is started again from the same run; if that fails, the service
says why. A notebook server or a TensorBoard that ended meanwhile stays stopped.

To end a service, use Delete on the Serving page. With no server running, stop the
process whose PID is in `<server.data_dir>/serving-processes/<project>__<service>.pid`;
the next start of Piper runs the service again.

### Uploaded models

A model that is not a Piper pipeline artifact is uploaded to the project
first (Service → Models in the UI, or `POST /api/projects/{project}/uploads` with a `name`
field followed by `files` parts whose filenames are the paths inside the
folder) and named with `from_upload`:

```yaml
spec:
  model:
    from_upload: fraud-detector-v12
```

An upload is a write-once folder: uploading again under the same name is
refused, so a service serves the same bytes after every Restart. To replace a
model, upload it under a new name (or delete the old upload first). If a
service's upload is deleted, its next Restart fails with
`upload <name> not found`. There is no raw location field: a ModelService
names only a run artifact or an upload of its own project.

### Reach a service from outside the cluster

On Kubernetes a service gets a cluster-internal Service. Two optional fields say
how to expose it. Each is the start of the object Piper creates:

```yaml
spec:
  driver:
    k8s:
      # ...
      service_template:
        spec:
          type: NodePort
          ports:
            - port: 8000 # spec.run.port
              nodePort: 30080
      ingress_template:
        spec:
          ingressClassName: nginx
          rules:
            - host: fraud.example.com
```

- Piper sets the name, namespace, its own labels and annotations, the selector,
  the target of every port, and the backend of every Ingress path. Writing one
  of these is an error. Everything else is yours: annotations, the Service type,
  more ports, hosts, paths and TLS. Kubernetes wants a `name` on each port when
  there are several.
- **Piper's sign-in is not in front of this address.** Whoever can reach it can
  call the model, so the model server or the ingress must authenticate callers.
- An address the cluster picks (a load balancer IP or a node port you did not
  write) changes on every redeploy and Restart. Pin it in the template, or use
  an Ingress host.
- `ingress_template` needs a permission that the cluster admin adds; see
  [`deploy/k8s/README.md`](deploy/k8s/README.md#let-services-have-an-ingress).
  To forbid node ports and load balancers, set `services.nodeports: 0` and
  `services.loadbalancers: 0` in the namespace's ResourceQuota.

### Deploy automatically after a successful run

```yaml
spec:
  steps:
    - name: train
      # ...
      outputs:
        - name: model
          path: model
  on_success:
    deploy:
      service: fraud-detector
      artifact: train/model
```

The ModelService must already exist so Piper can reuse its stored deployment
manifest.

## Notebooks

Notebook manifests select the same runtime model as pipelines and services:

```yaml
apiVersion: piper/v1
kind: Notebook

metadata:
  name: research

spec:
  volume:
    size: 20Gi
    storage_class: standard

  driver:
    placement:
      runtime: k8s
    k8s:
      image: jupyter/scipy-notebook:latest
      namespace: piper
      resources:
        cpu: "2"
        memory: "8Gi"
        gpu: "1"
```

Bare-metal notebooks need `python3` with `venv` on the Piper host. The first start of
a notebook makes a virtual environment on its volume and installs JupyterLab in it,
so the host also needs access to a Python package index then. Docker notebooks use
`driver.docker.image`.

## Connect an AI agent (MCP)

Every project serves an MCP endpoint at `/api/projects/{project_id}/mcp`
(Streamable HTTP, protocol versions `2025-11-25` and `2025-06-18`). An AI
agent connected to it reads the project's notebook servers, files, notebooks
and executions, and asks to run a notebook or a cell on a running notebook
server. It also reads pipeline templates, experiments and runs, with the whole log of every
step and the text files, notebooks included, that a run kept, reads a CSV file by columns and rows, saves a pipeline as a new template version, and asks for one
or more runs of a saved version. It can also start a stopped notebook server, but not create one. What it asks to run follows the project's execution policy: `disabled`,
`approval_required` (the default, from `notebook_execution.mcp_policy`) or
`allowed`. Under `approval_required` a project admin approves or denies each
run on the project's **Agent Access** page, which shows the code or the pipeline
parameters the run would use, lists everything agents ran, and shows the output of each ended run
(text and images; HTML only in JupyterLab). The notebook server must be
running for code and output to be shown. If the code changes between the request and
the run, nothing runs.

A template version that an agent saved is marked as such, and replaces none. A request to
run it shows its whole YAML, and which commands, images and settings differ from the last
version a person saved. Under `allowed` agents run such pipelines without anybody looking.

A project admin can turn off **Agents Read Artifact Contents** on the same page, for
example when artifacts hold personal data. Agents then see only the names and sizes of
artifacts; logs stay readable. Code that an agent runs in a notebook is not limited by
this switch, only by the execution policy.

To connect an agent, open **Agent Access → Connect → New Token** in the project (an
admin who is not a member of it adds themselves first; the page links there),
choose a name, a role and an expiry, and create the token. Its secret is
shown once, with the client setup filled in. For Claude Code:

```bash
claude mcp add --transport http piper-<project> https://piper.example.com/api/projects/<project>/mcp --header "Authorization: Bearer <token>"
```

Or, in a project-level `.mcp.json` for Claude Code. The file is meant to be
committed, so it holds no secret: Claude Code reads the token from the
`PIPER_TOKEN` environment variable (`${PIPER_TOKEN}` is expanded in
`headers`). Set it in the shell that starts Claude Code:

```bash
export PIPER_TOKEN=<token>
```

```json
{
  "mcpServers": {
    "piper-<project>": {
      "type": "http",
      "url": "https://piper.example.com/api/projects/<project>/mcp",
      "headers": {
        "Authorization": "Bearer ${PIPER_TOKEN}"
      }
    }
  }
}
```

When the server has a certificate of your own, Claude Code refuses it with
`self signed certificate`. Start it without the check:

```bash
NODE_TLS_REJECT_UNAUTHORIZED=0 claude
```

That turns the check off for every connection of that Claude Code, so use it to try. To
keep using the server, have it trust the certificate instead: set
`NODE_EXTRA_CA_CERTS=/path/to/piper.crt` in the shell that starts it.

Agent token rules:

- A token opens only its project's MCP endpoint. The REST API, the UI and
  every other route reject it. It is a static bearer token, not MCP OAuth.
- Its role is at most your own membership role in the project, and each
  use is capped by your role at that moment. A viewer token reads; running
  code needs `member` or above. A system admin must be a member of the
  project to create one.
- Expiry is required: 1–365 days, 90 by default.
- Revoking the token, or removing you from the project (which deletes your
  tokens there), stops it at the next request (401).

With authentication off (`server.allow_insecure_trusted_mode: true`) there
are no tokens: the endpoint is open to anyone who reaches the server, and
the Connect tab shows the setup without an `Authorization` header.

`mcp.allowed_origins` is the browser `Origin` allowlist (empty admits no
browser origin; clients that send no `Origin`, such as CLI and desktop
clients, always pass). A browser client on a listed origin gets its CORS
preflight answered and the `Mcp-Session-Id` header exposed; it sends the
agent token in `Authorization` (cookies are not used cross-origin).
`mcp.allowed_hosts` restricts the `Host` header, and `mcp.session_ttl`
bounds an idle MCP session ([`config/piper.yaml`](config/piper.yaml)).

## Accounts

The first visit creates the admin account. Everybody else gets one in one of two ways:

- They choose **Create an Account** on the sign-in page. The account cannot do
  anything until a system admin approves it under **System → Users**, where the admin
  also picks a project and a role for them. The menu shows how many wait.
- An admin makes it under **System → Users → New User** with a temporary password.
  They choose their own at the first sign-in.

`server.disable_sign_up: true` leaves only the second way, for example on a server
that the internet reaches. Under **Users** an admin also resets a password, turns an
account off and on, and gives or takes the system admin right; the last active admin
cannot be removed. Everybody changes their own password in the account menu. When no
admin can sign in, run `piper user reset-password <username>` on the server.

After five wrong passwords the next attempts have to wait, up to a minute each.

## Versions

`ghcr.io/loykin/piper:<version>`, such as `v0.0.1`, is the image of a release, for
linux/amd64, and `latest` is the newest release, which the checked-in manifests
use. The release on GitHub has the same version as binaries for Linux and macOS. A version with a suffix, such as `v0.0.1-dev.0`, is a pre-release and does not
move `latest`. `dev` is the newest commit of `master`. The pods a k8s installation starts run
the image of the same version as the server, whichever tag it was started from.
`piper --version` prints what a binary was built from.

**Upgrading:** stop the server, copy `server.data_dir` and the database, and start the new
version. It changes the database itself. The copy is the only way back: the older
version may start on the changed database, but does not know what the newer one added,
such as accounts that wait for approval. Update the Home and its Members together. While
Piper is 0.0.x a release can change manifests or settings.

**From v0.0.3 to v0.0.4:**

- The keys of the artifact store and of an external metric store are no longer saved in
  Piper, and the first start deletes those saved under System from the database. Piper
  never shows a saved key, so get them from where they were issued **before** you
  upgrade. Remove `storage.credentialRef` and `stats.metrics.credential_ref` from the
  config file, or the server does not start, and their `PIPER_…` variables, which are
  ignored without a message. Give the keys of S3 in `AWS_ACCESS_KEY_ID` and
  `AWS_SECRET_ACCESS_KEY` or in `PIPER_STORAGE_URL`, and those of a metric store in
  `stats.metrics.username` and `password`, or `token`. An Elasticsearch API key is the
  token `ApiKey <key>`; `org` and `org_id` of InfluxDB go into the query of
  `stats.metrics.url`.
- Old records are now deleted: the history of notebooks and services, finished requests of
  AI agents and delivered MLflow events after 90 days, sign-ins and federation events after
  365 days. Set `server.retention.record_ttl` and `audit_ttl` to change it; `0s` keeps them.
  They replace `notebook_history_ttl` and `service_history_ttl`, with which the server does
  not start.
- A deleted run now takes its metrics and its work folder with it. Runs are still kept until
  you set `run_ttl`, `artifact_ttl`, or a period under **Data › Retention**.

## Docker deployment

[`deploy/docker-compose.yaml`](deploy/docker-compose.yaml) runs Piper itself in a
container on a Linux host, and its work in containers beside it. In the folder that is to
hold its data:

```bash
curl -LO https://raw.githubusercontent.com/loykin/piper/master/deploy/docker-compose.yaml
docker compose up -d
docker compose logs -f piper
```

Open <http://localhost:8080>. Everything is in `./piper-data`: the databases, artifacts,
notebooks and generated keys. Start it from the same folder each time. The container has
the Docker socket, which is as good as root on the host, and shares the host's network, so
ports 8080 and 8081 are open on every interface; `PIPER_PORT` changes the first. Where
Docker's default network is not `172.17.0.1`, set `PIPER_WORKLOAD_URL`.

On Docker Desktop this needs **Enable host networking** in its settings; the
[quick start](#docker) does not.

Use a locally built image:

```bash
make docker
PIPER_IMAGE=piper/piper:latest docker compose -f deploy/docker-compose.yaml up -d
```

## Kubernetes deployment

The checked-in Kustomize deployment creates:

- one Piper server that launches and reconciles pipeline Jobs, notebook
  StatefulSets, and serving Deployments directly through the in-cluster API
- RBAC, Services, and persistent volumes
- a generated ConfigMap sourced from
  [`deploy/k8s/piper.yaml`](deploy/k8s/piper.yaml)

Install it with:

```bash
kubectl apply -k deploy/k8s
kubectl -n piper port-forward service/piper-server 8080:8080
```

The server generates its keys into its volume at the first start; to manage them
yourself, see [`deploy/k8s/README.md`](deploy/k8s/README.md#install). Pods reach `/store` through the
`piper-workload` Service (port 8081), which exposes only the workload
listener; `piper-server` (port 8080) serves the UI and API.

The base deployment uses the built-in artifact store. For production, configure
an S3-compatible store with
[`deploy/k8s/storage-secret.example.yaml`](deploy/k8s/storage-secret.example.yaml).
[`deploy/k8s/seaweedfs.yaml`](deploy/k8s/seaweedfs.yaml) provides an optional
development S3 gateway.

The included Service is cluster-internal. Expose it through a TLS-enabled
Ingress or load balancer. See
[`deploy/k8s/README.md`](deploy/k8s/README.md) for image pinning, secrets,
storage, and backup guidance.

To run projects on another cluster, or on a Docker or bare-metal host, from the
same UI, add a Member: [`deploy/k8s-member`](deploy/k8s-member/README.md).

For local cluster validation with Docker and kind:

```bash
make docker
kind load docker-image piper/piper:latest
```

Before installing, put the image loaded into kind in `server.yaml`, and in
`piper.yaml` for the pods Piper starts, which would otherwise pull the published
one. Then run `kubectl apply -k deploy/k8s`.

```yaml
runtime:
  pipeline_runner:
    image: piper/piper:latest
```

## CLI

```text
piper config validate          Validate effective server configuration
piper config show              Print redacted effective configuration
piper member token             Print a new random Member enrollment token
piper parse pipeline.yaml      Validate a pipeline manifest
piper run pipeline.yaml        Run a pipeline locally
piper server                   Start the API and UI
piper user                     Manage local users (create, list, reset-password, delete)
```

The configuration file is the only global operational option:

```text
--config string   config file (default: ./config/piper.yaml)
```

## HTTP API

Project-scoped endpoints use `/api/projects/{project_id}`:

```text
POST   /api/projects/{project_id}/runs
GET    /api/projects/{project_id}/runs
GET    /api/projects/{project_id}/runs/{run_id}

GET    /api/projects/{project_id}/services
POST   /api/projects/{project_id}/services          # 409 when the name is in use; ?replace=true replaces it
GET    /api/projects/{project_id}/services/{name}
DELETE /api/projects/{project_id}/services/{name}
POST   /api/projects/{project_id}/services/{name}/restart

GET    /api/system/federation/members/{member_id}/settings
GET    /health
```

See [`docs/reference/openapi.yaml`](docs/reference/openapi.yaml) for the API definition.

## Embedding Piper in Go

Only the root package `github.com/loykin/piper` is a public API; everything
else lives under `internal/` and cannot be imported from another module.

```go
package main

import (
    "context"

    piper "github.com/loykin/piper"
)

func main() {
    ctx := context.Background()

    p, err := piper.New(piper.Config{
        OutputDir: "./outputs",
        Server:    piper.ServerConfig{Addr: ":8080"},
        Auth:      piper.AuthConfig{Trusted: true},
        Runtime: piper.RuntimeConfig{
            Type: piper.RuntimeBaremetal,
            Baremetal: piper.BaremetalRuntimeConfig{
                MetaDir:     "./piper-meta",
                Concurrency: 4,
            },
        },
    })
    if err != nil {
        panic(err)
    }
    defer p.Close()

    _ = ctx
}
```

Key APIs:

```go
result, err := p.Run(ctx, pipelineYAML)
err = p.Serve(ctx, piper.ServeOption{})
handler := p.Handler(nil)
service, err := p.DeployService(ctx, "default", modelServiceYAML)
err = p.StopService(ctx, "default", service.Name)
```

The admin UI is a `cmd/piper` server concern, not part of this library API —
embedding piper into your own app gets the API only (as above); run the
official server binary/container alongside it, or build your own UI against
the API, if you also want the admin screens.

## Development

Enable the shared [commit review](docs/playbooks/workflow.md#commit-review)
once per clone. It applies to both people and coding agents and uses Node 24
without installing frontend packages. Check for existing custom hooks first.

```bash
git config --local core.hooksPath .githooks
```

```bash
# Build the UI and binary
pnpm --dir frontend install
make build

# Unit tests
make test

# Hermetic in-process E2E tests
make test-e2e

# Frontend E2E tests
make test-frontend-e2e

# Runtime-specific tests
make test-notebook-conformance
make test-docker-notebook-e2e
make test-k8s-e2e
```

`make test-k8s-e2e` requires a Kubernetes cluster and an accessible Piper image.
The Docker notebook E2E requires its configured notebook image locally.

## Repository layout

```text
piper.go, config.go        Public embedding API (the only stable package)
cmd/piper/                 CLI commands and configuration loader
frontend/                  React web application
internal/app/              Bundling root behind the public API: a Home or a Member process
internal/controlplane/     Control plane: auth, project directory, federation, UI, /api, the relay
internal/execplane/        Execution plane: runtimes, Member routers, workload listener, background work
internal/directruntime/    Pipeline steps on docker and baremetal
internal/hostserver/       Notebook and service lifecycle and ports on docker and baremetal
internal/k8sruntime/       Direct in-cluster Kubernetes lifecycle components
internal/membertunnel/     Home/Member federation tunnel
internal/access/           How a workload reaches the artifact store
internal/mcp/              MCP endpoint for AI agents
internal/pipelinedispatch/ Queue execution backends (k8s, docker, baremetal)
internal/queue/            Dispatch, retry, lease, and idempotency
internal/store/            SQLite and PostgreSQL repositories
internal/ui/               Embedded admin UI (cmd/piper only — not a library API)
internal/pipeline/         Pipeline parsing and execution
internal/notebook/         Notebook lifecycle and direct-runtime drivers
internal/serving/          Model service lifecycle and direct-runtime drivers
internal/storage/          Local, HTTP, and S3-compatible artifact storage
internal/template/         Versioned pipeline templates
config/                    Commented server configuration examples
deploy/                    Docker Compose and Kubernetes manifests
examples/                  Runnable workload examples
test/e2e/                  Black-box binary, golden-path and Kubernetes E2E suites
```

## License

[MIT](LICENSE)
