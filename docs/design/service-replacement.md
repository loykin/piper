# Replace a running service: the old one answers until the new one does

> Status: Partially implemented (the manifest types, the tree)

## Problem

**A new version stops the service.** `serving.Manager.Replace` is the only way a service is
deployed again: a deploy over the same name, Restart and `on_success.deploy`. On every
runtime it stops the old deployment and then starts the new one. Nobody is answered while
the new one loads its model, which takes minutes for a large one, and when it cannot start,
the old one is gone. On k8s the cluster can do better by itself, and Piper does not let it.

**Commands that overlap get mixed.** `serving.Manager` has no order among the commands for
one service. Reproduced on 2027-01-02 with the real Manager and k8s driver and a fake
cluster: deploy B has stopped the old one, deploy A then runs as a whole, and B goes on.

```
row run: run-B   status: running   |   image in the cluster: A
history: run-old stopped, run-old stopped (replaced)
```

Piper says that B answers, and A does. `RestartService` checks by itself that the service
did not change while its model was read; `on_success.deploy` does not, so it can put the
YAML it read before over one that a user has saved since. The longer a replacement takes, the more
commands meet one, so both problems are solved together.

What others do:

- [Kubernetes](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/)
  starts the new pods beside the old ones (`RollingUpdate`, the default) or ends the old
  ones first (`Recreate`). A rollout that cannot finish leaves the old pods running, is
  reported, and is not rolled back. An update during a rollout replaces that rollout.
- [KServe](https://kserve.github.io/website/docs/model-serving/predictive-inference/rollout-strategies/rollout-strategy-standard)
  hands `deploymentStrategy` to the Deployment.
- On plain hosts something else has to switch the traffic:
  [kamal-proxy](https://github.com/basecamp/kamal-proxy) for containers.

## Non-goals

- Two versions at once on docker and baremetal, see Alternatives.
- Canary, traffic shares, an automatic rollback, autoscaling. Piper is not to build a canary
  of its own. If one is wanted, the k8s driver can hand it to
  [Argo Rollouts](https://argo-rollouts.readthedocs.io/en/stable/features/canary/), and nothing
  above the driver changes: a canary is two deployments of a service that
  both answer for longer. The same holds for an operator of Piper's own. Nothing is prepared for either now.
- A form field for the strategy. `replicas` has one because people ask for a number; the
  default here is right until a GPU is short, and then the failure says so.
- A queue of commands that outlives the request.

## Design

### The tree

A service is a name. Under it are its deployments, and each of them has one definition, which
never changes, and one state, which only the runtime knows.

```
service (project, name)
├── deployment 7f3a   definition + model run   running    answers
└── deployment 9c1e   definition + model run   starting   the newest: what the user wants
service_history                                           deployments that ended
```

Who answers for what, from the top down. A part knows the one below it only by what it says to it.

| Part | Is responsible for | Is not |
|---|---|---|
| UI, `POST /services`, `on_success.deploy` | saying what is wanted | what is there now |
| Manager | the order of commands; adding a deployment; telling the driver | how one replaces another; any status |
| driver (k8s / docker, baremetal) | making the newest run and ending the others; the state of each, by its id | the service; history |
| `StatusSink` | writing what the driver reports | judging it |
| repository | moving an ended deployment to history; what a service is, from its deployments (the view `services`) | |

A new way of replacing, be it a canary, an operator or two containers on one host, is a change in one driver.

### Three rules

1. **The newest deployment is what is wanted.** A deploy adds one. Nobody edits one.
2. **A deployment is there until the driver says it has ended.** Then it goes to
   `service_history`, as soon as there is a newer one. The newest stays, also when it has ended, and
   shows why there is no service.
3. **A service is `running` while one of its deployments is.** If none is, its status is that
   of the newest. One place says so, the database view `services`, which has the deployment that
   answers, or else the newest, for every name. The list sorts and pages by status, so it cannot be
   worked out above the query.

They have no exception for a runtime. On docker and baremetal the old deployment has ended before the
new one starts, so there is only ever one to see, as today. On k8s there can be two, and three when a
deploy meets a rollout: Kubernetes then
[scales down every older version at once](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#rollover-aka-multiple-updates-in-flight),
and each of them can still answer.

### Commands: one at a time, and the last one counts

These are the rules of Kubernetes, for every runtime. What docker and baremetal do not get is
the rollout, not the rules.

| Command | Starts from | Then |
|---|---|---|
| Deploy (`POST /services`) | the YAML sent | adds a deployment |
| `on_success.deploy` | the newest YAML, with the run that finished | adds a deployment |
| Restart (as `kubectl rollout restart`) | the newest YAML and its run | adds a deployment |
| Delete | nothing | the driver ends all of them |

- Manager carries out one command per service at a time, under a lock for its name. A command does not
  wait for the rollout of the one before. Reading the model stays outside of the lock: on
  baremetal it can download for minutes, and Delete must not wait for that.
- **A command that starts from a deployment is refused when that is no longer the newest**, as
  Kubernetes refuses a write that is based on an older version. Restart and `on_success.deploy` hand Manager the id
  they read. `RestartService` has this check today and `on_success.deploy` lacks it; it moves into
  Manager. A refused automatic deploy is logged, as its failures are today.

The lock is in memory. An installation is one process, and after a restart no command is
half done that somebody still waits for.

### The contract

`Deploy(spec, replaces)`: run this deployment in place of those. The driver alone decides when
those end. Every report and `Logs` carry the deployment's id; a report about one that is
not there is dropped. `Stop` ends all of a service.

| | How the driver replaces | The old one ends |
|---|---|---|
| k8s, `RollingUpdate` (default) | updates the Deployment; the cluster does the rest | when the new one is ready |
| k8s, `Recreate` | the same update; the cluster ends the old pods first | before the new one starts |
| k8s, the address changes | Stop, then create, as today | before the new one starts |
| docker, baremetal | Stop, then start, as today | before the new one starts |

If a replacement fails, the newest is `failed` with its reason and the one before answers on, where the
runtime kept it. Nothing is rolled back. Restart tries again; a new deploy, of a repaired version or
of the old one, takes its place. Kubernetes goes on trying too, and when that helps, the
deployment is `running`.

### The manifest: where a setting is written is where it acts

A setting goes straight down: the block that it is written in is the part that applies it. No part above
acts on it, and no other driver reads it.

| Block of a ModelService | Says | Applied by |
|---|---|---|
| `metadata.name` | which service | Manager |
| `spec.model` | which folder | the artifact resolver, before Manager |
| `spec.run`, `spec.options` | what runs, the same on every runtime | every driver, each in its way |
| `driver.placement` | which runtime | the driver's `ValidateSpec` |
| `driver.k8s` | how Kubernetes runs it: image, `replicas`, `resources`, templates, `strategy` | the k8s driver alone |
| `driver.docker`, `driver.process` | the same for these | that driver alone |

This did not hold: all kinds shared one `DriverSpec` and one `SpecOptions`, so each accepted what only another can do.
Tried on 2027-01-02, all accepted without a word:

| Written | On | What happens |
|---|---|---|
| `driver.k8s.replicas` | a step, a Notebook | nothing; the pipeline editor carries it too |
| `driver.process.env` | a step, a ModelService, a TensorBoard | nothing; only a notebook reads it |
| `options.timeout` | a ModelService, a Notebook, a TensorBoard | nothing; only a step has it |
| `driver.process.gpus` | a docker service or step | the docker driver applies it, though it has `driver.docker.deploy` for that |

`service_template` and `ingress_template` were refused elsewhere by a function that each kind had to call
(`RejectExposure`), and `strategy` would have been the third that somebody must remember.

**A kind's type has the fields that the kind has.** Strict decoding then refuses the others with their name, and
there is nothing to call. `NotebookDockerSpec` does this already: the common block, and what only a notebook has.
In the same way a ModelService gets its own k8s block (`replicas`, `service_template`, `ingress_template`, `strategy`),
a notebook its own process block (`env`), and a step its own options (`timeout`). `RejectExposure` goes. The docker
drivers stop reading `driver.process`.

The same rule inside the k8s block: `resources` with only `cpu` took the whole `resources` of the container in
`pod_template` away, and with it the GPU of another vendor, which can only be asked for there. Each of `cpu`, `memory` and
`gpu` sets its own entry, by one function for steps, notebooks and services.

A block of another runtime stays allowed: one definition can carry `k8s` and `docker`, and the installation uses its own.

### k8s

`driver.k8s.strategy` is the `strategy` of a Kubernetes Deployment, decoded strictly and
handed on unchanged. Without it the cluster's default applies. It is in the `k8s` block because
only that runtime has it: what means the same everywhere (`model`, `run`, `options`) is common, what one
runtime has is in its block under that runtime's own name. In `docker` or `process` it
is an unknown field and so refused, not ignored.

- **The address is never updated.** It is `driver.k8s.namespace`, `run.port`, `service_template` and
  `ingress_template`. All deployments of a service share one Service, so a deploy that changes one of these
  ends the old ones first. The Service and the Ingress are created and deleted only, as
  [service-exposure-templates](service-exposure-templates.md) decided, and Piper's account needs no new
  permission. Any other redeploy does not touch them: a load balancer keeps its address, and nobody waits
  for its finalizer.
- **The id is a label of the pods** (`piper.io/deployment`), not of the selector, which cannot change. It makes every
  deploy a rollout, a Restart too.
- **A deployment is `running` while a pod of it is ready.** Today's test counts the ready pods of the
  Deployment, old ones included. So a service with three of four replicas is `running`
  now, and answers; until now it was refused.
- **It is `failed`** when none is ready and a pod of it fails (`k8smanifest.PodFailureReason`, asked
  for that id), or when the cluster reports `ProgressDeadlineExceeded` and the pod is still on no node. The
  latter is new and needed: beside the old version a GPU can be missing, and such a pod waits without
  an error. The reason is the scheduler's own message. It also ends today's endless `starting` of a first
  deploy that fits nowhere. The deadline alone is not a failure: a large image and a large model
  together may take longer than its 10 minutes.
- **The older ones have ended** when the cluster has finished the rollout, by the test of
  `kubectl rollout status`: every replica is of the newest and available, and no old one is left. Not when
  one has no pod at the moment: Kubernetes may be replacing it.
- **The access Secret is one per deployment**, with the id in its name. Under one name an old pod that
  restarts would read the new version's credentials. It is deleted when the deployment has ended.
- An annotation of the Deployment names the older ones that have not ended. So the driver finds them, and
  their Secrets, also after a restart of Piper; it may not list Secrets.

### docker and baremetal

`host.Driver.Deploy` stops what it replaces and starts the new one: the two calls that Manager makes
today, moved to the driver. `hostserver` keeps the id with the server, as it keeps its name. A start that fails
leaves no service, as today. That is the documented limit: a service that must not pause belongs on k8s.

### UI and API

- `GET /services` and `GET /services/{name}` keep their shape: one entry per name, with the deployment
  that answers, or the newest when none does. `update` is the newest when that is another one: id, run,
  artifact, status, reason, creator, times; the YAML only in the second.
- `…/logs` and `…/logs/stream` take `?update=true` for the log of the newest.
- The list shows the update's status beside the service's; the panel has an Update section with the model, status,
  reason and log.
- The pipeline editor drops what a step no longer has.
- The 409 `service_exists` and the replace dialog no longer say that replacing stops the service: that
  depends on the runtime, and the text says so.

## Is there a hole?

Every state that two deployments and a command can be in, and the rule that answers it.

| Case | Answer |
|---|---|
| Two deploys at once | The lock puts them in order, the later one is the newest (rule 1) |
| A deploy meets a rollout, and its own version is broken | Every older one keeps its row and run while it may answer (rule 2); the service is `running` (rule 3) |
| The old version dies while the new one starts | Nothing answers and the service shows the newest; no pod of either, no wrong `running` |
| A late report of a version that is gone | Its id is not there: dropped |
| The name is deleted and used again | The same |
| The run of an old version is deleted while it answers | Refused: every row under the service holds its run. A pod that moves to another node downloads the model again |
| The cluster refuses the update | The newest is `failed` with the cluster's words, nothing else changed |
| A setting is written where it cannot act | The manifest is refused and names the field |
| docker cannot stop the old one | The newest is `failed`, the old one is still `running`, which is true |
| Piper restarts in the middle | The k8s driver reads id and annotation, `hostserver.Recover` the id in the meta file |
| Piper stops between the row and the runtime | The newest stays `starting`, as today; the next command replaces it |

The first version of this document had two places, the service and its update, and a step that turned one into
the other. It failed the second case: a deploy that met a rollout removed the update's row though that version might already
answer, and its run was no longer held.

## Tree nodes changed

- L1: [serving](../architecture/components.md#serving) (the tree, the three rules, the order of commands),
  [contract-runtime-driver](../architecture/components.md#contract-runtime-driver),
  [contract-manifest](../architecture/components.md#contract-manifest),
  [contract-rest](../architecture/components.md#contract-rest),
  [contract-db](../architecture/components.md#contract-db),
  [retention-deletion](../architecture/components.md#retention-deletion) (each deployment holds its run),
  [ui](../architecture/components.md#ui).
- L2: [serving](../playbooks/backend/serving.md) (Manager, History, Drivers, Logs),
  [manifests](../playbooks/backend/manifests.md) (`strategy`),
  [runtime-drivers](../playbooks/backend/runtime-drivers.md) (the id).
- `docs/guide` and the README: strategy, what a failed update looks like, `Recreate` for a GPU or a
  volume that only one pod can hold.

Removed in the same change: Stop and the history row in `Manager.Replace`, the check in `RestartService`, the
table `services`, the single access Secret, `RejectExposure`.

## State: new or changed owners

| State | Owner | Parent and name | Readers |
|---|---|---|---|
| `service_deployments`, in place of `services`: its columns, `id`, and `number`, which says which is the newest: a clock can go back | serving: Manager adds and deletes rows, `StatusSink` writes their status | the service: key (`project_id`, `name`, `id`) | API, proxy, `execstore` holds |
| `service_history` | serving: the repository, in the transaction that ends a deployment | unchanged | unchanged |
| access Secret per deployment | serving, k8s driver | the deployment | its pods |

The service itself has no row: it has no property of its own but its name. `services` becomes a view of this
table, so what reads a service today goes on reading it there, and nothing writes to it.

## Interfaces changed

- `folderserver.Driver`: see "The contract".
- Manifest: `driver.k8s.strategy`, for a ModelService only, and the types by kind above. Fields that did nothing are
  now refused.
- Events: none. `service.status` is published when a deployment's status changes, as today, so a rule on
  `failed` also tells of an update that failed while the old version answers.

## Interactions with existing features

- [x] Project scoping: the key starts with the project; names in the cluster have it too.
- [x] Deletion / cascade: Delete has the driver end everything, then removes the rows. Project delete goes
  through the same Delete. `runTables` and `ServiceWithModel` read the new table.
- [x] Status machines: one writer, `StatusSink`.
- [x] Runtimes: above.
- [x] TensorBoard shares the drivers and stays Stop, then Deploy, with nothing to replace and an empty id. Nobody
  depends on its answer, and rereading its logs is what its Restart is for.
- [x] Notebooks and TensorBoards have no order of commands either, and need none here: the definition under a name
  never changes after Create, so two commands cannot mix two versions. The worst is a start that reports the
  other one's server as being in its way.
- [x] Retention: history as today, now with the time at which the old version really ended.
- [x] Auth / roles: unchanged. Nothing new is handed to a workload.
- [x] Storage backend: not touched.
- [x] Remote Member: the Member that owns the project does all of it; the Home passes the answer on.

## Conflicts with principles and ADRs

None. [ADR 0008](../decisions/0008-no-pre-release-compatibility.md): there is no second path for old deployments. The
migration gives them an empty id, and what runs of them has none, so the two match. An empty id also gives the name
that their access Secret has.

## Limits

- During a rollout old and new answer side by side. A client that needs one version throughout uses `Recreate`.
- The new version needs room beside the old one. A GPU that only one can have, or a volume in `pod_template` that
  only one node can mount, needs `Recreate`. Without it the update fails after Kubernetes' default of 10 minutes, and the
  old version answers all the time.
- Connections to an old pod end with it, in the pod's grace period.
- Two runs that finish while the model of the first is still being copied: the later deploy can be refused. Restart
  does not help, as it keeps the run; deploy again.

## Alternatives

- **Two at once on a host.** Piper's proxy reads the endpoint per request, so a new server on a second port would
  be a switch. But it cannot work with a fixed `run.port`, callers that use the address directly would not follow, and
  name, container, files and work directory of `hostserver`, which notebooks share, are one per name. A lot for the
  runtime on which people try things out. It would be a change of that driver alone.
- **`if k8s` in Manager.** Shorter, and the next difference between runtimes would go there too.
- **The service and one update**, as two tables or two sets of columns. See "Is there a hole?".
- **The row is what is wanted, the cluster knows what runs** (as KServe does). Then the run that still answers is not held
  and can be deleted, and the UI names a model that does not answer.
- **Hold commands until the rollout is over.** A broken version would block its own repair.
- **Update the Service and Ingress in place.** Needs `get`, `update` and `delete` on Ingresses, which the admin would
  have to grant, for a change that is rare.

## Test plan

- Each row of "Is there a hole?" is a test, with the real Manager and a driver that answers when told to. The reproduction
  above is the first. After each: rows, history and what runs agree.
- Common repository suite, SQLite and PostgreSQL: add, end, the service's status from its deployments, lists, delete, holds,
  and the migration of a service that is there.
- Manifest: for each kind, every field of a driver and options block is either applied by a driver test or refused. The four
  rows above are refused.
- k8s driver with a fake cluster: no update of the Service, an address change, Secrets per id, three versions, a pod that
  fits nowhere.
- `k8s_e2e` on kind, with a client that asks all the time: no failed request during a redeploy; a broken version leaves the
  old one answering and shows its reason; a deploy, a Restart and a Delete during a rollout; a redeploy that changes the port.
- Golden path on all three runtimes, and `TestLostServicesAreRestartedOnStartup`, unchanged.
- UI: a service with an update that starts and one that failed, at desktop width.

## Order of work

Each step is complete by itself.

1. **The manifest types** (done): each kind has its own fields, `RejectExposure` is gone. `strategy` then has one place to go.
2. **The tree** (done): `service_deployments`, the three rules, the order of commands, the contract with ids. It repairs what is wrong
   today. Every driver still ends the old one first.
3. **k8s**: update the Deployment, `strategy`, Secrets per deployment, states by id.
4. API, UI, guide.

## Rollout notes

One migration per database: the new table with the rows of `services`, and the view in the place of the old table. No configuration and no new
Kubernetes permission. A running service is not touched until its next deploy.
A stored definition with a field that never did anything is refused at its next start, with the name of the field
([ADR 0008](../decisions/0008-no-pre-release-compatibility.md)); what runs can still be stopped and deleted.
