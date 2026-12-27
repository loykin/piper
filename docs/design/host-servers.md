# Host servers: one lifecycle for notebooks and services on docker and baremetal

> Status: Implemented

## Problem

A notebook server and a service are the same thing to the Piper host: one long-running
server under a name, which is started, watched until it answers, stopped, and found again after
a restart. [The execution model](../architecture/execution-model.md#state-ownership--the-server-is-authoritative)
states one rule for both. The code has it twice, in eight files with 2,523 lines:

| Layer | Notebooks | Services |
|---|---|---|
| state: start, wait, stop, recover, report | `notebook/dispatch/localdriver` (550) | `serving/dispatch/localdriver` (411) |
| docker | `notebookdriver/docker` (548) | `servingdriver/docker` (391) |
| process | `notebookdriver/process` (293) | `servingdriver/process` (200) |
| contract between them | `notebookdriver` (63) | `servingdriver` (67) |

`Recover` of the two process drivers differs in names and types only. The two `drivertest`
packages are the same file with another import. So a fix reaches one copy, and the other keeps
the fault. The copies disagree today:

| Case | Notebooks | Services |
|---|---|---|
| The container is gone when `Stop` reaches it (the exit watcher was faster) | stopped | the stop fails |
| Found after a restart while still starting | shown `running` when it answers | shown `running` at once, a documented limit |
| A dead container cannot be removed at startup | Piper does not start | ignored |
| Who knows that an exit was asked for | the local driver | the local driver, and the docker driver again (`stopCh`) |

Two faults are in both copies:

- The container's name is cut to 48 characters, project id included. Two notebooks or services of
  a project whose names differ only after that get the same name, and the second cannot start.
  Project ids and names may have 63 characters each.
- On docker, `Stop` returns before the container is removed; the exit watcher does that later. The
  execution model says that nothing of a run exists once its stop has returned.

## Non-goals

- **The managers, the tables and the REST API of notebooks and services.** They differ for good reasons.
- **k8s.** There the kubelet is the one implementation, and the driver only reads what it reports.
  Its two drivers are compared after this change, with its result known.
- **Pipeline steps.** A step ends by itself, has a result file, a deadline and attempts, and the queue
  asks for one attempt by key. `internal/directruntime` is already its one lifecycle.
- Two installations on one Docker daemon. `Recover` finds servers by label, as today.
- New features, settings or states.

## Design

### Three parts, each knowing one thing

```text
notebook.Manager            serving.Manager
      │ notebook.Driver           │ serving.Driver          unchanged contracts
notebook local driver       serving local driver            what to run
      └────────────┬──────────────┘
             hostserver.Runtime                             its state
                   │ hostserver.Engine
          ┌────────┴────────┐
   hostserver/docker   hostserver/process                   how this host runs it
```

This is the split Kubernetes and Nomad have. In Kubernetes separate controllers decide what to run, and
[the kubelet](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/) runs and probes every
pod the same way. A Nomad [task driver](https://developer.hashicorp.com/nomad/plugins/author/task-driver)
has one start, wait, stop and recover, and recovers from what its start returned.

**`hostserver.Runtime`** is the only place that judges the state. It has one instance for notebooks and
one for services.

```go
// Server is one long-running server on this host. The engine keeps all of it with
// the workload, so a restart of Piper finds everything it needs there.
type Server struct {
	ProjectID, Name string
	Port            int    // on 127.0.0.1; zero: Start chooses (service-port.md)
	ReadyPath       string // answers once the server is up
}

// Launch is one start of a server.
type Launch struct {
	Run          func(ctx context.Context, onExit func(Exit)) error // ctx ends when the start is stopped
	Secrets      []string      // masked in a reported reason
	ReadyTimeout time.Duration // zero: no limit
}

func (r *Runtime) Start(s Server, prepare func(context.Context, Server) (Launch, error)) (Server, error)
func (r *Runtime) Stop(ctx context.Context, projectID, name string) error
func (r *Runtime) Recover(ctx context.Context) error
func (r *Runtime) Active() []Server
func (r *Runtime) Logs(…) error      // workloadlog.Read, unmasked
func (r *Runtime) RemoveLog(…) error
```

It reports `running`, `stopped` or `failed` with a reason, through one callback given to `New`.

**`hostserver.Engine`** is what a host runtime does to one server: `Stop`, `Recover`, `Logs`,
`RemoveLog`. Starting is not in it, because its input is what differs: the docker engine has
`Run(ctx, Server, ContainerCreateOptions, onExit)`, the process engine `Run(ctx, Server, ProcessSpec, onExit)`.
So no shared type has a docker half and a process half, and nothing in the runtime or an engine asks
whether it runs a notebook or a service.

**The local drivers** keep what only they know, and turn it into a `Server` and a `Launch`:

| Notebooks | Services |
|---|---|
| volumes, `notebook.port_range`, the Jupyter token | the model folder, `serving.WorkloadEnv` |
| `prepare`, the venv, no `ReadyTimeout` | `run.command`, `run.health_path`, a `ReadyTimeout` of 10 minutes |
| masking of a shown log | the same |

`notebookdriver/{docker,process}` and `servingdriver/{docker,process}` keep `ValidateSpec` and the
building of the container options or the process, and lose everything about its life.

### Life of a server

1. **Start** registers the name and the port, or refuses one that is active, and returns. In its own goroutine it
   calls `prepare` and `Run`, then asks `ReadyPath` until it answers, and reports `running`.
2. **Not ready in time:** it takes the last line of the log as the reason, stops the server and reports `failed`.
3. **Exit:** it reports `failed` with the last line, or `stopped` after exit code 0.
4. **Stop** interrupts a start and waits for its end, stops the server through the engine, and reports
   `stopped`. It holds the runtime's lock for the report, so nothing about that run follows. When the
   engine fails, nothing has ended: the server is watched on as in 1 and 2. The name is taken until the
   stop has returned, also when the server is seen to exit before.
5. **Recover** asks the engine what is there. A server that lives is waited for as in 1, with no time
   limit; until it answers its row stays as it is. One that is over is reported. The reason of a server found
   this way has no last line, as today: the values to mask in it are not kept with the workload.

An exit that was asked for is told from one that was not in the runtime only.

### Engines

**Docker**

- The container's name is `piper-<kind>-<project>__<name>`, not cut. It is unique, so `Stop` and `Logs`
  address the container by it. The exit watcher has the id from the start: when the container is gone, the
  name may already be that of the next one. The drivers' maps of container ids go.
- `Server` is in the container's labels. `Recover` is the only one that lists.
- `Stop` returns when the container is removed. One that is already gone is a success.
- At startup a dead container that cannot be removed is logged, and its end is reported. The next start
  of that name removes it or fails with the reason.

**Process**

- The files are `<project>__<name>.{pid,meta.json,log}` in the directory the composition root passes, as for
  services today. `Server` is the content of the meta file.
- provisr stays the only one that starts, stops and finds a process
  ([runtime-drivers](../playbooks/backend/runtime-drivers.md#lifecycle-and-reporting)).

### Removed

- Both copies of the state code in the local drivers: `activeNotebook` and `activeService`, `observed`,
  `failDeploy`, `Stop`, `Recover` and the exit reasons; the notebook driver's `reservedPorts`.
- Both docker drivers' `Stop`, `Logs`, `Recover`, watchers, id maps and `stopCh`; both process drivers'
  `Stop`, `Logs`, `Recover`, meta files and file names.
- `Recoverable`, `RecoveredHandle`, `StartedHandle` and `DeployRequest`, in both contracts where there are two;
  one of the two `drivertest` packages.
- `process.ProcessSpec.HealthPath`, which nothing reads.
- `notebook_servers.pid`, which is written and never read, and `services.pid`, which nothing writes, with its
  field in the API and its row on the Serving page.

### When to stop

The change is worth it only if it takes away. It is given up, and this document says so, if:

- the non-test code is not clearly smaller than 2,523 lines (the estimate is 1,800);
- the runtime or an engine needs to know which kind it runs, or gets an option that one kind uses to
  change the order of the steps above. `ReadyTimeout` is a value, not such an option;
- a test of today's behaviour has to be weakened, other than for the differences in "Problem".

## Order of work

One change, because two lifecycles next to each other is the fault:

1. `hostserver` with its two engines and one contract test, which every engine passes.
2. Services on it; their old code goes.
3. Notebooks on it; their old code goes.
4. The columns and fields in "Removed", and the documents.

## Limits

- The 10 minutes a service has to answer end with the Piper that started it. After a restart Piper cannot
  tell a service that never answered from one that is busy, and stopping a busy one would be worse. The row
  stays `starting` until the service answers, exits or is stopped.
- The exit code of a process that ended while Piper was down is unknown. It is reported `stopped`, as today.
- An image pull when Piper ends: unchanged, see the execution model.

## Tree nodes changed

- L0: [execution model](../architecture/execution-model.md): "the runtime's driver alone judges" names
  `hostserver.Runtime` for docker and baremetal.
- L1: [notebooks](../architecture/components.md#notebooks), [serving](../architecture/components.md#serving)
  (code paths; the containers, processes and files they start are kept by `hostserver`),
  [ui](../architecture/components.md#ui) (the PID row).
- L2: [runtime-drivers](../playbooks/backend/runtime-drivers.md) gets the rule: a long-running server on the
  host has one lifecycle, `hostserver`, and a driver adds only what to run.
  [serving](../playbooks/backend/serving.md) and [notebooks](../playbooks/backend/notebooks.md) lose their
  copies of the lifecycle and the limit on adopted services.
  [package-layout](../playbooks/backend/package-layout.md) lists the new packages.
- `scripts/check-driver-imports.sh`: `internal/hostserver` is a driver package. A check in
  `make lint` fails when a package under `internal/notebook` or `internal/serving` uses `ContainerWait` or
  `ProcessSupervisor`.

## State: new or changed owners

| State | Owner | Written by | Read by |
|---|---|---|---|
| which servers of this host are active | `hostserver.Runtime`, in memory | itself | itself |
| labels of a container, meta, PID and log file of a process | `hostserver`'s engines | the engine, at a start | the engine |

The status of a row keeps its one writer, `notebook.StatusSink` and `serving.StatusSink`. `Runtime.Start`
does not report `starting`; the manager has written it. Endpoint, token, work dir and env are returned by
`Driver.Start` and stored by the manager (`SetRuntime`), and no longer also by a report.

## Interfaces changed

- [contract-runtime-driver](../architecture/components.md#contract-runtime-driver): `notebook.Driver` and
  `serving.Driver` stay. The contracts below them (`notebookdriver`, `servingdriver`) shrink to `ValidateSpec`
  and building a start; `hostserver.Engine` is new. Defined in runtime-drivers.
- [contract-db](../architecture/components.md#contract-db): two columns leave the baseline.
- [contract-rest](../architecture/components.md#contract-rest): `pid` leaves the service response.

## Interactions with existing features

- [x] Project scoping: no change. A server's name begins with its project id.
- [x] Deletion / cascade: no change. Delete calls `Stop` and `RemoveLog`, as today.
- [x] Status machines: no new state or writer. The one visible change is that a service found after a
  restart no longer turns `running` before it answers.
- [x] Runtimes: docker and baremetal, and their recovery, above. k8s does not change.
- [x] Retention: none; the log file keeps its limit (`processlog`).
- [x] Auth / roles: no change, and nothing new is handed to a workload.
- [x] Storage backend: no change; the model plan stays with the serving driver.
- [x] Remote Member: the same code runs there; nothing crosses the relay but the missing `pid`.

## Conflicts with principles and ADRs

None. P4 (each rule lives in one place) and P5 (replace at the owner, delete the old path in the same change)
ask for it. [ADR 0001](../decisions/0001-one-runtime-per-installation.md): the engine is still picked once, in
`runtime_composition.go`. [ADR 0008](../decisions/0008-no-pre-release-compatibility.md): no code for old
labels, files or columns.

The [§9 checklist](../architecture/overview.md#9-keeping-this-document-true): no new data (1), nothing new to a
workload (2), a start's values are fixed when it is made (3), no fallback or compatibility code (4), no mode or
flag (5), no table of the overview changes (6).

## Alternatives

- **Fix the differences in both copies.** The smallest change now. From 2026-12-25 to 12-27 five commits
  changed both copies for one reason each, and a sixth (`4f2f37c8`) changed notebooks and left services with
  the limit above.
- **Share helper functions, keep two state machines.** Removes lines but not the fault: the order of the steps
  is what goes wrong, and it would still exist twice.
- **One driver for notebooks, services and steps.** A step ends and is asked for by attempt. The shared
  code would be full of cases (checklist 5).
- **One neutral start description, like a pod spec, that each engine translates.** Every docker option of a
  notebook would have to go through it to reach the one engine that knows it.
- **A generic `Runtime[S]` over the engine's input.** The type parameter would go through both local drivers
  only to be handed on. A function does the same.

## Test plan

- **Contract test for engines**, one, run by the process engine always, and by the docker engine with a fake
  client always and with a real daemon in CI: a server starts, answers, exits with and without an error, is
  stopped in every state, is found after a restart with all fields of `Server`, and can be started
  again at once after a stop. Stopping one that is gone succeeds.
- **Runtime tests** with a fake engine: the state tests both local drivers have today, once. For notebooks, two
  starts at the same time get two ports, and an ended notebook's port is free again, also after a restart.
- **The differences and faults in "Problem"**, each as a test that fails on today's code: the stop race, a service
  that still loads after a restart, a dead container that cannot be removed, two names that are equal in their
  first 48 characters.
- Unchanged and passing: the notebook and serving e2e on docker and process, golden e2e on both runtimes and
  through a Home, `make lint`.
- By hand on a baremetal server: restart Piper while a service loads and while a notebook installs.

## Rollout notes

Stop all notebooks and services before the upgrade. The new version does not find servers that an older one
started: their labels and files have another form. They would run on without Piper, and have to be stopped by
hand. Notebook volumes and models are not touched. A database made before keeps the two columns, and nothing
reads them.
