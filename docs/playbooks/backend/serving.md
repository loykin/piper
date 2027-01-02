# Serving

> Read this when: changing ModelService deploy, its drivers, status or history.
> Parent: [components.md#serving](../../architecture/components.md#serving)

## Manager

- A service is a name; its deployments are the rows of `service_deployments`, and what the
  service is now is the view `services`: the newest deployment that runs, or else the newest.
  Nobody writes to the view or works the status of a service out anywhere else. `Repository.Get`
  and `List` read it; `serving.Newest` is the version that is wanted, which Restart and
  `on_success.deploy` start from. The newest has the highest `number`, not the latest time: a
  clock can go back ([design](../../design/service-replacement.md)).
- `serving.Manager` runs one command per service at a time (`turns`), and the last one counts.
  Nothing slow belongs under that lock: the model is read before. A command that starts from a
  deployment hands it to `Manager.Deploy` as `from`, and is `ErrNotNewest`, a 409, when somebody
  has deployed or deleted meanwhile (`TestDeploysAtOnceTakeTurns`,
  `TestAutoDeployDoesNotUndoALaterDeploy`).
- `Manager.Deploy` is the only deploy entry point. It validates a ModelService (manifest rules,
  then the runtime driver's gate `Driver.ValidateSpec`: placement.runtime and the
  runtime's image/namespace rules, also with an empty placement) before
  writing any row, so a rejected redeploy answers 400 and leaves the current service
  untouched; it adds a deployment and hands the driver the older ones to replace. How and when
  those end is the driver's alone; do not stop anything in Manager for a deploy. Manager alone
  marks a deployment failed; callers must not.
- Serving status writes carry a reason the same way (`Repository.SetStatus`,
  `service_deployments.reason` / `service_history.reason`): a deploy error, a health check
  that did not succeed in time or the last output line before the process or
  container exited (`hostserver.Runtime`), and on K8s the exited container's
  exit code, reason and termination message, or why its image cannot be pulled.
- `Driver.Stop` ends the deployments it is given, all of a service, and reports each `stopped`,
  its last report about them. There is no `stopping`
  status, and a `failed` deployment keeps `failed` and its reason
  (`StatusSink.Update`), so its history row is the real
  outcome. If the driver fails, nothing is written
  (`TestTheOldOneCannotBeStopped`). A report after Stop's
  would leave a stopped service `running`, so each driver makes them under one
  lock: `hostserver.Runtime` checks that the deployment is still current, the K8s
  driver does not stop within an `Observe` tick
  (`TestObserveDoesNotReviveAStoppedService`). A report about a deployment that has no row
  is dropped.

- No status clears the address (`endpoint`) Deploy assigned: a failed service
  on K8s may run again at it. Whether a service can be reached is its status,
  which the proxy checks and the UI follows.

## History

- `service_history` holds one row per deployment that ended, under the end
  status rule notebook history follows (`internal/history`): `stopped` or
  `failed`, never a live status. The repository alone moves a deployment there, in the
  transaction that ends it (`End`), adds the next one (`Add`) or deletes the service
  (`Delete`): when it has ended and there is a newer one. The newest stays and shows why there is
  no service. The driver says `replaced` (`history.ReasonReplaced`) of a live one that it
  ended for a newer one (`TestReplacedDeploymentsGoToTheHistory`).
- A row's end is the deployment's `updated_at`, the moment it stopped or failed,
  not the later delete or redeploy that archives it. So a report that changes nothing (drivers
  repeat them after a server restart) is not written (`StatusSink.Update`).
- The wire shape is `history.Entry` plus the service's own fields; the
  columns `deployed_at`/`stopped_at` are `started_at`/`ended_at` on the wire,
  as for notebook history. `deployed_at` is the row's `created_at`, which every
  deployment sets anew.
- `history.Entry` holds only fields every history fills. A field one history
  leaves empty belongs to the other's own type: `endpoint` (where the
  deployment served) is a service-history field. No history carries a `pid` — the pid of
  an ended process means nothing. The `pid` columns of both history tables
  and `notebook_history.endpoint` are no longer written or read.

## Drivers

- Serving has the same `docker`/`baremetal` direct-runtime treatment:
  `internal/folderserver/host.Driver` implements `folderserver.Driver`
  with `internal/hostserver` for the life of a service
  ([runtime-drivers](runtime-drivers.md#lifecycle-and-reporting)) and
  its docker/process backends for what it runs,
  selected the same way in `internal/execplane/runtime_composition.go`
  (`composeServingRuntime`). It ends the deployment it replaces first: a name has one
  port and one set of files on a host. The manager's deploy is fully
  synchronous: it writes the row as `starting` *before* `Driver.Deploy`, so a
  status the runtime reports while Deploy is still running (a process that
  exits at once, a K8s Deployment the observer already lists) has a row to
  land on, then records only the runtime fields Deploy returned
  (`Repository.SetRuntime` — endpoint, namespace, never
  status); a `Driver.Deploy` error marks the row `failed`. So
  `host.Driver.Deploy` itself returns fast; a start
  that fails is reported `failed` with its reason, not returned to the deploy
  request. A service is `running` when `spec.run.health_path` answers, also one
  found after a restart. It has 10 minutes for that, `run.prepare` included
  (`folderserver.StartLimit`, the one place of the number, for K8s too). A limit:
  they end with the Piper that started it. After a restart Piper cannot tell a
  service that never answered from one that is busy, so the row stays `starting`
  until the service answers, exits or is stopped.
- On baremetal a service's PID, meta and log files are in the directory the
  composition root gives the engine, `server.data_dir/serving-processes/`
  (`servingProcessDir`); there is no host-wide default. `Recover` adopts every meta
  file it finds there, so the directory must belong to exactly one
  installation: a shared one makes a server adopt another installation's (or
  a killed test run's) service and refuse a deploy as already active.
  A baremetal service outlives `piper server` on purpose: `App.Close`
  does not stop services, and
  `composeServingRuntime` calls `Recover` at the next start, which takes over
  a living process and reports a dead one `stopped` with the reason
  `history.ReasonLost`: it ended with the host, or with the container that Piper
  runs in. `App.restartLostServices` then starts such a service again as Restart
  does, once: the model, the credentials, the port and `run.prepare` are resolved
  anew. One that cannot start is `failed` and says why. A service stopped with
  `StopService` has no such reason and stays stopped. provisr does not do this: its
  `Recover` never starts a process, and what a start needs is not in its PID file
  (`TestLostServicesAreRestartedOnStartup`). Don't stop services on
  shutdown; users end them with the Serving page's Delete (README "Model
  serving" and the `runtime.baremetal` comment in `config/piper.yaml` say so).
  `deployService` (`service_api.go`, `resolveServiceModel`) resolves the
  source with `artifact.Resolver` (which folder) and plans it with
  the composed folder planner (`composeAccess`: `access.HostFolders` or
  `access.FetchFolders`, how this runtime gets it) *before* `Deploy` is
  called. Manager makes the `folderserver.Spec` of it and the ModelService
  (`ModelService.server`): the variable `PIPER_MODEL_DIR` and the mount path
  `/piper/model` are serving's, not the driver's. For
  baremetal and docker `Folder.HostDir` is the folder under the
  `LocalStore` root or a staged copy under `OutputDir/cache/`
  ([storage](storage.md#model-folders-for-serving)); drivers never choose
  or download a model location themselves.
  `deployService` calls `serving.Manager.Validate` *before* resolving the
  model, and a source that does not exist (`artifact.ErrNotFound`) is a
  400 before anything is stopped or replaced; keep that order.
  `deployService(ctx, projectID, yaml, pinnedRunID, from)` is the only deploy
  path (overview §2.2, A3), and it replaces. Only the `POST /services` handler
  refuses a name in use: 409 `service_exists` unless `?replace=true`
  (`TestCreateServiceOverExistingNeedsReplace`). `POST /services` passes `""`
  and resolves the YAML's `run`; `RestartService` passes the newest deployment's `run_id`;
  `on_success.deploy` (`App.deployRun`) passes the run that
  just finished. A pin replaces only the `from_artifact.run` handed to the
  resolver: the stored YAML is always the bytes the user sent (never
  re-marshaled), and a pinned run that is gone is
  `artifact.ErrNotFound`, never a fallback to `latest`. Direct-mode
  Docker serving
  bind-mounts that resolved directory read-only at `/piper/model` and sets
  `PIPER_MODEL_DIR` to the container path; a host path in an environment
  variable alone is not reachable from inside the container.
  What every runtime hands the program is `folderserver.Spec.Env`. The port
  reaches it as `PIPER_SERVICE_PORT`: `run.port`, or without one what the driver
  chose, which is `hostserver`'s on docker and baremetal
  ([runtime-drivers](runtime-drivers.md#lifecycle-and-reporting)) and 8000 on
  K8s. Manager hands on what the user wrote and stores the endpoint that `Deploy`
  returns; don't choose or check a port above the driver. All three
  runtimes (baremetal, docker, k8s) expand `$VAR`, `${VAR}` and `$(VAR)`
  placeholders such as `$PIPER_MODEL_DIR` in `run.command` and `run.prepare` against
  the env the workload gets. `folderserver.Spec.Argv` does it and gives a driver what the
  workload runs: the command, or with `run.prepare` a shell that runs that first and
  becomes the command. The shell starts nothing else, so a stop, the log and the exit
  are the command's. A name that is not in it stays as written, for a shell to read; never
  look it up in Piper's own environment, which holds its keys.
- Serving also has a K8s direct-runtime path:
  `internal/folderserver/k8s.Driver` implements `folderserver.Driver`
  directly against `kubernetes.Interface` (Deployment + Service), the same
  separate-package split as notebook's for the same reason (K8s serving needs
  a Deployment/Service lifecycle, which the kubelet watches, not `hostserver`). A K8s pod cannot reach Piper's local
  filesystem, so the planner gives this driver `Folder.Fetch`
  (`<runtime.workload_url>/store`, the project token, the key) and the
  driver always delivers the model (artifact or upload) through an
  `artifact-download` init container (`/piper internal artifact-download
  --access-file /piper-access/access.json --prefix <key> --destination
  /piper-artifact`, reusing `cfg.Runtime.K8s.PipelineRunnerImage` as the
  fetcher image, the same binary Pipeline's K8s runtime uses for runner
  pods) that populates an `EmptyDir` volume mounted read-only into the
  serving container. The access travels in one Secret per service,
  `piper-svc-<16 hex of sha256(project, name)>-access`, whose key
  `access.json` (a JSON `proto.Access`) is a 0444 file volume mounted into
  the init container alone: never env, never on the serving container,
  and never the store's own URL or credentials, whatever the backend. Stop
  deletes it with the Deployment.
  The pod starts from the user's `driver.k8s.pod_template`, as on Pipeline
  steps and notebooks, and the driver sets its own fields on top: the
  container named `serving` in the template is the service's, others are
  sidecars, and `driver.k8s.resources` sets that container's as
  [manifests](manifests.md) says. `options.env` reaches it through `k8smanifest.WorkloadEnv`, shared
  with notebooks: a plain value is literal, and a credentialRef's value is an
  `env.<NAME>` key of the same Secret, which the container refers to and the
  log stream redacts. In `run.command` such a variable expands in the kubelet,
  so its value is not in the Deployment.
  The Service and the Ingress start from `driver.k8s.service_template` and
  `ingress_template` in the same way (`exposure.go`). Piper sets on both the
  name, namespace, labels and annotations; on the Service the selector, a port
  `run.port` and every port's target; on the Ingress every backend. Without
  `service_template` it is a ClusterIP Service, without `ingress_template` there
  is no Ingress. Don't add a case for one controller or cloud.
  Deploy creates them before the Deployment: `Observe` reports what has a
  Deployment, so a refusal by the cluster keeps its reason.
  The Service owns the Ingress, so Piper deletes only the Service, with
  foreground propagation, and needs no permission to delete an Ingress
  (`TestTheServiceOwnsItsIngress`).
  Stop deletes it first and waits until it is gone, at most a minute, because a controller's finalizer can hold them and the next
  Deploy creates objects of the same names. Only then, under `observeMu`, it
  deletes the Deployment and reports `stopped`; the wait is outside that lock.
  Past the limit Stop fails and names the Service
  (`TestStopWaitsForTheAddressToBeGone`, `TestStopFailsWhenTheAddressStays`).
  Stop reads the namespace from the stored YAML: a Deploy that failed recorded
  none in the row.
  `Endpoint` is a plain `http://<name>.<ns>.svc.cluster.local:<port>` URL;
  `internal/serving/proxy.go` reverse-proxies directly to whatever URL is stored.
  Same constraint the docker/baremetal serving driver has — `Deploy` returns
  fast with `status=starting`, and the real `running`/`failed` transition is
  detected by the same kind of long-running `Observe` background goroutine
  notebook's K8s driver uses. It reports what it sees on every tick and keeps
  no copy of what it reported: the row is what a report is compared with.
  `running` means what it means on the other runtimes: the container answered
  the health check once after it started. The driver hands `health_path` to
  Kubernetes as a `startupProbe`, not a readiness probe, which would keep
  asking and take a server busy with a long request out of service. A probe
  accepts only 2xx and 3xx, so for the default path `/`, which on the other
  runtimes any answer below 500 satisfies, it checks that the port is open.
  On every runtime a service that has not answered after `StartLimit` is
  stopped, and so `failed`: loading a large model takes minutes.
- `failed` on K8s, for services and notebooks, is decided by one function,
  `k8smanifest.PodFailureReason`: the workload is not ready and a container of
  it has exited (now, or before its present restart), or its image cannot be
  pulled. It stays `failed` until the workload is ready, so a crash loop is one
  failure and not one per restart. Don't decide it by the waiting reason
  `CrashLoopBackOff`: the kubelet shows a container that waits for its restart
  as `terminated` or as `waiting`, whichever it has at hand.

## Logs

- `GET /services/{name}/logs` (all there is now, as text) and `…/logs/stream`
  (viewer) read the log of the current deployment through `Driver.Logs`
  ([runtime-drivers](runtime-drivers.md#lifecycle-and-reporting)). Nothing is
  stored: on docker and k8s it is gone with the container or pod, on baremetal it
  stays until the service is deployed again or deleted.
- While the row is not `stopped` or `failed`, the stream reads on from its last
  line whenever the source ends, so a replaced pod or a broken connection does
  not end it.
- A backend's `OnExit` hands over the last line of a failed service, read before the
  container is removed: it is the failure's reason
  (`TestFailureReasonHasTheLastLine`).

## Predict proxy

- `services.endpoint` is an address beside the runtime (the cluster's DNS, the Member
  host's loopback), so a browser cannot be sent to it. The UI's Open goes through this
  proxy (`servicePredictURL`), as a notebook's does, and shows `endpoint` as text.
- `internal/serving/proxy.go` forwards `/services/predict/{name}/…` without
  Piper's credentials
  ([api-conventions#proxies-to-workloads-and-members](api-conventions.md#proxies-to-workloads-and-members);
  check `TestProxyStripsPiperCredentials`). A client that calls the predict
  endpoint with `Authorization: Bearer <piper token>` is authenticated by
  Piper, and the header stops there: the model server never sees it. A model
  that needs its own auth must take it in another header, a cookie or the
  body, never `Authorization`.
