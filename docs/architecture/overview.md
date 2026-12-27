# Piper Architecture — Data Ownership and Processing Flow

> Status: Accepted (2026-12-05). §1–§3 describe the **target** structure; where today's code still differs, the statement is labeled **Today**. §4 lists the gaps and §8 the order that closes them. The decisions behind the target are in §7; accepted ADRs in [`decisions/`](../decisions/) win where they differ.

This document defines **who owns Piper's data, what it is named, and who moves it where**. Which component owns which state and contract **today**, and where two writers share state, is mapped in [components.md](components.md).
It has one goal: remove bug potential and inconsistency through structure. Adding missing structure and removing bolted-on complexity are two sides of that goal.

Code that changes a rule below should change this document in the same PR. The automated checks for that are proposed in §9; none exist yet.

## 1. Principles and sources

| # | Principle | Source |
|---|---|---|
| P1 | **Ownership is in the name.** Every resource and stored object has exactly one parent, and that parent prefixes its name (row key, storage key): `projects/<p>/…`. Checking ownership is one name comparison. | Google AIP-122: resource names alternate collection/ID segments; at most one canonical parent |
| P2 | **Reference across consistency boundaries by ID only, and hand off between stages with immutable values.** A later stage never re-interprets the live state of an earlier one. | Vernon, *Effective Aggregate Design*: reference other aggregates by identity; invariants hold only inside the boundary |
| P3 | **A workload receives access to its own project only.** Credentials that open the whole installation never leave the server. | Kubeflow (runs in the user's namespace, per-namespace credentials), SageMaker (per-job execution role) |
| P4 | **Each rule lives in one place.** The same decision (address translation, name generation, state rules) is never made in two places. One deep module with a small interface owns it. | Ousterhout, *A Philosophy of Software Design*: deep modules, information hiding |
| P5 | **Make the bad case impossible instead of defending against it.** No unused features, legacy-compat paths, after-the-fact sweeps, rollbacks, or status restoration. Piper is pre-release, so there is nothing to stay compatible with ([ADR 0008](../decisions/0008-no-pre-release-compatibility.md)). A wrong structure is replaced at its owner, and the old path is removed in the same change. No layering on top of it: no wrappers, fallbacks, dual reads or guards around a wrong structure. | Ousterhout: "define errors out of existence"; YAGNI |
| P6 | **Server logic lives in `internal/`; the root package is the only public API.** No `pkg/` that looks public while depending on `internal/`. | go.dev "Organizing a Go module": server logic in `internal`, binaries in `cmd/` |

## 2. Data model — who owns what

**Target.** Current gaps are in §4.

```
Project
├── NotebookServer, NotebookVolume      (mutable workspace)
├── TemplateVersion ─ Snapshot           (immutable: YAML + source snapshot)
├── Run ─ Step ─ Attempt ─ Artifact      (artifacts immutable once the step succeeds)
├── Service                              (long-running, points at a pinned Run)
├── Schedule, Viewer, Upload
└── (installation-scoped, outside projects) User, Session, system credentials, settings
```

### 2.1 Names
Target names. Today's owner of each table and key prefix: [components.md](components.md). Every key below is built by `internal/objectkey`. **Today** there are no artifact rows; uploads have rows (`uploads`, unique `(project, name)`).

| Object | Row lookup | Storage key |
|---|---|---|
| Run artifact | `(project, run, step, artifact)` | `projects/<p>/runs/<run>/<step>/<artifact>/…` |
| Step attempt's log | `(project, run, step, attempt)` | `projects/<p>/runs/<run>/<step>.<attempt>.log` |
| Template snapshot | `(project, snapshot)` | `projects/<p>/snapshots/<id>/…` |
| Upload | `(project, key)` | `projects/<p>/uploads/<key>` |

- Only `internal/objectkey` builds storage keys and the local paths derived from them (`OutputDir/work/`, `OutputDir/cache/`); a CI lint (`scripts/check-objectkey.sh`) enforces it.
- Every repository method on a project-owned resource takes `projectID` (`WHERE project_id=? AND …`). Another project's row reads as "not found" (404), directly and through a Home relay (`TestProjectBoundaryContract`, `TestProjectBoundaryContractThroughHomeRelay`).
- Deleting a project is deleting its rows plus the `projects/<p>/` prefix. There is no separate orphan cleanup ([deletion](../playbooks/backend/deletion.md#project-delete)). Notebook/serving history rows deliberately outlive their project ([ADR 0002](../decisions/0002-no-general-soft-delete.md)); that exception stays.

### 2.2 Hand-offs between stages (P2)
Target hand-offs. **Today:** a run stores its own copy of the pipeline YAML, not a template version ID (`internal/pipeline/run/model.go`). The service pin (A3) is in place: deploy records the resolved run in `services.run_id`, and Restart, `on_success.deploy` and Pod recreation use a fixed run.

```
Notebook ─snapshot→ TemplateVersion ─run→ Run ─outputs→ Artifact ─deploy (run pinned)→ Service
```
| Value handed off | Created when | Afterwards |
|---|---|---|
| Snapshot | Template submit | Immutable. Editing the notebook does not affect existing versions |
| TemplateVersion | Template submit | Immutable. Target: runs reference it by version ID |
| Artifact | Step success | Immutable. Owned by its Run |
| Service model | At deploy, `latest` is resolved once to a run ID and stored on the service record (`services.run_id`); the stored YAML keeps what the user wrote | Restart and Pod recreation use that run. A new model only comes from an explicit redeploy (`POST /services`) or `on_success.deploy`, which pins the run that just finished |

## 3. Processing structure — who goes where

### 3.1 What a workload receives
Done (`internal/access`): pipeline steps (S5a) and serving models (S5b). The rules are in the [storage playbook](../playbooks/backend/storage.md#configuration-and-reachability).

| | baremetal | docker | k8s |
|---|---|---|---|
| Storage address | Local store path | `runtime.workload_url` + `/store` (the workload listener) | Same |
| Storage credential | None (same trust domain, §3.3) | **Project token**: `/store` allows only `projects/<p>/` | Same |
| Credential delivery | — | 0600 task file | Secret volume |
| Inputs and outputs | `PIPER_INPUT_DIR` / `PIPER_OUTPUT_DIR`, moved by the platform (agent) | Same | Same |
| Serving model | Host folder: under the store root, or a copy staged under the cache root | That host folder, mounted read-only at `/piper/model` | Fetched from `/store` with the project token by an init container; the access Secret is a file on that container only |

- One owner, `internal/access`, produces this table, one strategy per runtime picked at composition (`composeAccess`): `DirectSteps`/`StoreSteps` for pipeline steps, `HostModels`/`FetchModels` for serving.
- One key, `runtime.workload_url`, required for docker and k8s. It points at the execution plane's workload listener (`runtime.workload_addr`, default `:8081`), which serves only `/store`, `/metrics` and `/health`; the control listener (`server.http_addr`) serves no `/store`, so the address a workload is given carries no `/api` (S6a).
- Project token: `HMAC(server.workload_key, project ‖ projects.created_at)`, so a re-created project rejects old tokens. No stored state. Even with an s3 backend, steps go through `/store`; raw access keys never reach a step.
- `/metrics` takes only its own `server.metrics_token`, on both listeners; never a session or a storage token.
- A workload's own credentials, requested by its owner through `options.env` (`valueFrom`), are still delivered as env.
- **Remote Member.** The table applies per installation. A workload of a project owned by a remote Member runs on that Member's runtime, and its storage address is that Member's own `/store` with a project token derived from that Member's server key ([ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md), [design/federation.md](../design/federation.md#workloads-on-a-member)). Every execution plane, a Member and the Home process alike, serves `/store`, `/metrics` and `/health` on its own workload listener (S5c, S6a).

### 3.2 No external locations
Target: workload inputs accept only the names in §2. Paths that accept raw locations (`file://`, `s3://bucket/key`, arbitrary `http(s)://`) in user specs are removed.
External models and data come in as uploads (`projects/<p>/uploads/…`) first. Users choose only `git` (an external repository) or `local` (a notebook snapshot) as a source. The snapshot location is an internal value recorded by the server, not a YAML field.

**Today:** done. Serving takes `from_artifact` or `from_upload`; `from_uri` is rejected. Step sources are `git` and `local` only: a `local` step reads the snapshot of the run's template version (`runs.template_version_id`), and `run.url`, `run.snapshot_prefix` and `source: s3`/`http` are rejected.

### 3.3 Trust boundary per runtime
Done for pipeline steps (S5a): a docker/k8s step holds only its project's token, `driver.k8s.pod_template` may not reference a `piper-*` Secret or a `hostPath` volume, and baremetal logs its limit at startup. A workload's ServiceAccount stays with cluster RBAC, outside the guarantee.

| Runtime | Cross-project isolation |
|---|---|
| baremetal | **None.** Every workload runs as the same OS user as the server. Meant for a single team; stated in the docs and the startup log |
| docker | Container + project token + server-chosen mounts only |
| k8s | Namespace + project token + Secret |

The guarantee is that a workload reaches only its own project's data; it is not hostile multi-tenant isolation ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)). Trusted mode treats anything that can reach the control listener as a system admin, workloads included, so the guarantee needs auth on the control plane or a network policy on the control port ([storage](../playbooks/backend/storage.md#configuration-and-reachability)). On a federated installation each Member applies the row for its own runtime; the Home runs no workloads for projects it does not own.

## 4. Gap against current code

### 4.1 Add (A) — missing structure; each is a confirmed defect
None open. A1–A11 are closed (§8).

### 4.2 Remove (R) — bolted-on complexity that conflicts with the principles
Federation stays ([ADR 0006](../decisions/0006-federate-installations-for-several-runtimes.md)); its gaps are in [design/federation.md](../design/federation.md#gaps-against-the-target).

None open. R1–R8 are closed (§8); R8 moved every `pkg/` package under `internal/` (step 9).

### 4.3 Keep (K) — already consistent with the principles
- One storage per installation (one `storage:` block).
- Immutable template versions + snapshots (P2). On baremetal/docker, notebook volume reads use `os.OpenRoot`, so symlinks cannot escape the volume; on k8s they go through pod exec.
- The platform moves inputs and outputs; user code sees only the designated directories (same shape as the Kubeflow launcher and SageMaker).
- Manifest and config decoders reject unknown fields. Exception: `driver.k8s.pod_template` is re-decoded non-strictly (`internal/manifest/driver.go`).
- The execution contract is image + command + env ([ADR 0003](../decisions/0003-executor-knows-no-tools.md), [step contract](../playbooks/backend/pipelines.md#step-contract)).

### 4.4 Withdrawn proposals
Parts of an earlier draft solved the same problems with more machinery and were dropped: signed, expiring prefix-scoped tokens (→ project HMAC token), a ModelVersion registry (→ pin the run on the service), a shared state-machine package (→ align the notebook rule with serving), a full runtime-driver reorganization, config schema unification (no bug, only maintenance cost), and an installation ID (only matters on a dev machine running two installations against one Docker daemon). Revisit any of these only when it causes a real bug.

## 5. Comparison with similar projects

| Axis | Kubeflow (Pipelines + KServe) | SageMaker | BentoML | Piper (this document) |
|---|---|---|---|---|
| Ownership unit | Profile = namespace; the API server rejects requests for unauthorized namespaces | Account + execution role | Store / organization | Project, as a name prefix |
| Workload credential | Runs in the user's namespace with per-namespace credentials | Per-job execution role | Model baked into the image | Project token via `/store` |
| Training → serving | `storageUri`, Model Registry | Model package (versioned) → Endpoint | Bento `name:version` | Run pinned at deploy |
| Stated isolation limits | Docs state multi-user isolation is not a hard security guarantee against malicious users | IAM boundary | — | Trust boundary per runtime (§3.3) |

Not adopted: Kubeflow's split into many components (Piper is one binary), SageMaker's approval states and stages, BentoML's code + environment bundle (in Piper, the image owns the environment).

## 6. Non-goals
- Per-project storage, multiple storages.
- Per-object ACLs, signed or expiring tokens (project scope is enough).
- Legacy key or config compatibility, automatic migration (an old `data_dir` starts fresh).
- After-the-fact sweeps, rollback or status-restore code.
- Live cross-project reads. Sharing is an explicit copy into the target project's `projects/<p>/uploads/…` ([ADR 0007](../decisions/0007-projects-isolate-workload-data.md)).

## 7. Decisions
Decided 2026-12-05.

| # | Question | Decision | ADR |
|---|---|---|---|
| D1 | Remove federation? | No. Keep it: several runtimes are operated by federating installations | [0006](../decisions/0006-federate-installations-for-several-runtimes.md) |
| D2 | Guarantee cross-project isolation of workload data on docker/k8s? | Yes (A1, A2): a workload reaches only its own project's data; not hostile multi-tenant isolation. Baremetal has none, stated in the docs and the startup log | [0007](../decisions/0007-projects-isolate-workload-data.md) |
| D3 | Route workload storage traffic through `/store` with an s3 backend? | Yes. Raw storage credentials never leave the server; large-artifact performance is changed inside `planAccess` | [0007](../decisions/0007-projects-isolate-workload-data.md) |
| D4 | What happens to an old `data_dir` and stored specs? | No compatibility: no migration, no detection code; start fresh. This includes the old `storage.yaml` refusal, which is removed | [0008](../decisions/0008-no-pre-release-compatibility.md), [0009](../decisions/0009-remove-the-legacy-storage-yaml-refusal.md) |

## 8. Order
Each step is its own PR and lands with its checks from §9. Removal comes first so the additions touch less code.

1. **Remove**: done.
2. **Stop forwarding Piper credentials to workloads**: done.
3. **Drop raw locations**: done (R2, with A5, A8 and A11).
4. **Owned names**: A1 and R3 done (S4a, S4b); required `projectID` on repositories and run calls (A7, A9) done (S4c); R4 with A6 and A10 done (S4d); remote project lifecycle done (S4e: project delete runs on the owning Member, and the owner is fixed at creation). Step 4 is done.
5. **Access path**: done. A4 (`planAccess`) + A2 (project token, file delivery) + D3 (`/store` for every backend) for pipeline steps (S5a) and serving (S5b); the workload-only listener on Members (`/store`, `/metrics`, `/health`, S5c).
6. **Control/execution plane split** ([ADR 0010](../decisions/0010-separate-control-and-execution-planes.md), [design/control-execution-split.md](../design/control-execution-split.md)): the workload listener is its own listener everywhere (S6a, done); each plane owns its tables and database (S6b, done); the Local Member is reached only through the Member boundary (S6c, done); one relay for project APIs, the run domain on the Member router (S6d, done); plane packages, a Home without a runtime and Member-scoped system routes (S6e, done). Step 6 is complete.
7. **Federation trust and transport**: done. Enrollment hardening (G6: a per-connection delegation key derived with HKDF at enrollment, now a zero-config TLS tunnel with a channel-bound enrollment proof that never sends the token, a second live enrollment refused with keepalive dropping dead connections, a nonce per delegation that the Member accepts once) and flow-controlled stream frames (G7: a credit window per stream direction) ([design/federation.md](../design/federation.md#trust-model)); MCP already rides the streaming relay (S6d).
8. **Hand-offs**: done. A3 (S7a: Restart pins the deployed run, `on_success.deploy` pins the finished run and keeps the stored YAML); A5 and A6 landed earlier, in steps 3 and 4.
9. **Packages**: done. R8: every `pkg/X` moved to `internal/X` (`pkg/alerting` merged into `internal/alerting`, the one domain it shares with the delivery engine); the root package declares the public names its signatures use (`Pipeline`, `RunResult`, `Service`, `OwnerResolver`).
10. **Boundary e2e** on all three runtimes plus a Home+Member topology: notebook → template → run → serve → same model after Restart; another project's ids → 404/403, also through the Home; project delete removes the project's rows and objects, also on its Member (CI). Part A, a single installation on each runtime, is done: `runGoldenBoundary` runs after the golden path in `TestGoldenPath_{Baremetal,Docker,K8s}` (`test/e2e`), in CI (`golden-e2e`, `k8s-e2e`), with the in-process and docker e2e suites (`test`, `app-docker-e2e`). Part B, the same checks through a control-plane-only Home and a remote Member (two `piper server` processes, zero-config tunnel TLS, a token from `piper member token`), is done: `TestGoldenPath_HomeMember{Baremetal,Docker}` (`test/e2e`, in CI `golden-e2e`). Step 10 is done.

## 9. Keeping this document true

A document alone drifts, so each rule should get a check that fails when the rule is broken. Only the checks marked **exists** are in place; the others are proposed and land with the §8 steps. CI runs `make lint`, `go test`, the e2e suites, a frontend build and Playwright; there is no depguard config or PR template.

Current facts that a check will have to change:
- The Home+Member boundary e2e runs on a baremetal and a docker Member only; a k8s Member dialling a Home outside its cluster is not covered (the k8s golden harness deploys one installation).

| Rule | Proposed check |
|---|---|
| P1 only `objectKey` builds storage keys | Lint (grep in CI): no `"projects/"`, `"/runs/"`, `"snapshots/"` string assembly outside `objectKey` |
| P1 repositories take `projectID` | **Exists.** Route boundary test: for every registered `/api/projects/{p}/…` route, another project's id → 404, generated from the router so new routes are included automatically: `TestProjectBoundaryContract` (`internal/execplane`, in-process and over the tunnel). On each real runtime with the shipped config: `TestGoldenPath_{Baremetal,Docker,K8s}/OtherProjectIDsAreNotFound` (`test/e2e`, tag golden_e2e): another project's run, step logs, artifact, template, notebook, notebook volume, service, upload and schedule ids → 404 over HTTP, through the notebook and predict proxies too, and a deploy naming another project's run → 400 not found (A8) |
| P2 services use the pinned run | **Exists**: `TestServiceRestartKeepsDeployedRun`, `TestServiceRestartPinnedRunGoneIsNotFound`, `TestOnSuccessDeployPinsFinishedRunAndKeepsYAML` (`internal/execplane`), `TestE2E_OnSuccessDeployTriggersRedeploy` (tag e2e); on every runtime `TestGoldenPath_{Baremetal,Docker,K8s}/ServeRestartKeepsDeployedRun` (`test/e2e`): the notebook template's run is served through the predict proxy, a newer successful run with another parameter follows, and after Restart the service keeps the same `run_id` and serves the same model. Through a Home and a remote Member: `TestGoldenPath_HomeMember{Baremetal,Docker}/ServeRestartKeepsDeployedRun` (`test/e2e`) |
| Project delete removes rows and objects | **Exists** for a single installation: `TestGoldenPath_{Baremetal,Docker,K8s}/ProjectDeleteRemovesRowsAndObjects` (`test/e2e`): after `DELETE /api/projects/{p}` no row with the project's id is left in either plane's database (except the history tables and the federation audit log, which follow retention) and nothing under `projects/<p>/` in the store, work or cache root. On a remote Member: `TestGoldenPath_HomeMember{Baremetal,Docker}/ProjectDeleteRemovesRowsAndObjects` (`test/e2e`): `DELETE /api/projects/{p}` through the Home leaves no row of the project in the Member's `execution.db` or the Home's `control.db` (directory and memberships) and nothing under `projects/<p>/` in the Member's store, work or cache root |
| P3 workload scope | **Exists.** `TestStoreRoutesAreProjectScoped` (`internal/access`: A's token on `projects/B/…` GET, PUT and list → 403, no token → 401, for the local store, `MemStore` and an s3 fake), `TestTokenOfRecreatedProjectIsRejected`, `TestDockerRuntimeE2E_CommandCompletes` (no token or store URL in the container's argv or env), `TestPipelineDispatchCreatesJob` (`internal/k8sruntime/pipeline`), `TestDriverK8sSpecValidatePodTemplate` (`internal/manifest`); serving: `TestServingK8sDirectRuntimeLifecycle` (built-in and s3 store: the fetch goes through `/store` with the project token), `TestDeployFetchesThroughStoreWithAccessSecretOnInitOnly` (`internal/serving/dispatch/localdriver/k8s`), `TestModelPlanPerRuntime`; Member: `TestE2E_HomeWithDockerMemberWorkloadListener` (a Member-owned run through the Member's own `/store`; another project's token → 403) |
| P3 no raw locations | Manifest schema test: `from_uri`, `source: s3`, `snapshot_prefix` are rejected as unknown fields. **Exists:** `TestParseRejectsRemovedSourceFieldsAndValues` (`internal/pipeline`), `TestParseRejectsFromURI` (`internal/serving`) |
| P3 no Piper credentials upstream | **Exists.** A request through the notebook, serving or viewer proxy, locally and over the stream relay, reaches the upstream without Piper's auth cookies or `Authorization`: `TestStripPiperCredentials*` (`internal/tunnelproxy`), `TestProxyNotebookStripsPiperCredentials`, `TestProxyNotebookWebSocketStripsPiperCredentials`, `TestProxyStripsPiperCredentials` (`internal/serving`), `TestProxyViewerStripsPiperCredentials`, `TestTunnelProjectHTTPStreamStripsPiperCredentials` (`internal/membertunnel`) |
| P1 project scoping across federation | **Exists.** `TestGoldenPath_HomeMember{Baremetal,Docker}/OtherProjectIDsAreNotFound` (`test/e2e`): through a control-plane-only Home, another project's ids on the same Member → 404 for the same routes and proxies as above, including run artifact download, and a deploy naming another project's run → 400 not found; in process, `TestProjectBoundaryContract` over the tunnel |
| P4 address translation in one place | **Exists.** `scripts/check-store-route.sh` (`make lint`): no `"/store` literal outside `internal/access` |
| User-entered URLs checked in one place | **Exists.** `scripts/check-outbound.sh` (`make lint`): no IP address classification outside `internal/outbound`, and no HTTP client, transport or dialer outside an allow-list of packages calling admin-configured or internal endpoints ([api-conventions](../playbooks/backend/api-conventions.md#calling-user-entered-urls)) |
| Every project route declares its minimum role and enforces it | **Exists.** `TestProjectRoutesEnforceDeclaredRole` (`internal/execplane`): every `/api/projects/{p}/…` and `/projects/{p}/…` route reached through the Home has `x-piper-role` in openapi.yaml (or, for the browser proxies and MCP, an entry in its `x-piper-browser-routes`); one role below → 403, at the role → not 403 ([api-conventions](../playbooks/backend/api-conventions.md#project-roles)) |
| Agent tokens authenticate only MCP, within their project and role ceiling | **Exists.** `TestAgentTokenAcceptedOnlyOnMCP` (`internal/execplane`): the token on `/api/auth/me`, `/api/projects`, a project REST route and the notebook proxy → 401, on `…/mcp` → 200; `TestAgentTokenScope` (another project → 403, a viewer-role token cannot run code, removal while connected → 401), `TestAgentTokenMCPThroughRemoteMember`, `TestAgentTokenEffectiveRole`, `TestAgentTokenRejected` (`internal/auth`); with a real MCP client on every runtime and through a Home and a remote Member: the agent step of `TestGoldenPath_*` (`test/e2e`, `golden_mcp_e2e_test.go`: initialize at 2025-06-18, a read tool, a cell held for approval and run, revoke → 401) ([ADR 0011](../decisions/0011-agent-tokens-authenticate-only-mcp.md)) |
| The MCP edge check cannot be bypassed | **Exists.** `TestMCPHasOnePublicPathBehindTheEdge` (`internal/execplane`, built-in auth and trusted): a foreign `Origin` or a rebound `Host` on `/api/projects/{p}/mcp` → 403, `/projects/{p}/mcp` → 404 for every request, an allowed origin's preflight → 204 with CORS headers. The Member project router mounts each route at its one public path ([api-conventions](../playbooks/backend/api-conventions.md)) |
| P5 no legacy paths or sweeps | Change checklist item 4 below |
| §9 item 5: the runtime is chosen once | **Exists.** `scripts/check-runtime-names.sh` (`make lint`): no runtime-name literal, comparison against a runtime-name constant, or comparison of/switch on `runtime.type` or `placement.runtime` in Go outside `internal/manifest/runtime.go`, `internal/execplane/runtime_composition.go` and config validation; no `runtime.type` or runtime-name literal in frontend files outside the authoring forms ([runtime-drivers](../playbooks/backend/runtime-drivers.md#one-runtime-chosen-once)) |
| P6 package direction | **Exists.** `scripts/check-no-pkg-dir.sh` (`make lint`): no `pkg/` directory; `scripts/check-driver-imports.sh` (`make lint`): no package outside the composition roots (`internal/execplane`, `internal/app`, the root package, `cmd/`, `examples/`) depends on a runtime driver ([package-layout](../playbooks/backend/package-layout.md#driver-import-rule)) |

Change checklist (answer in the backend PR description; a process step, not enforced by a template):
1. Does this add data? → What is its owning parent and name (§2.1)?
2. Does this pass anything new to a workload? → Which cell of the §3.1 table, and does it go through `planAccess`? Does it hold for a workload on a remote Member?
3. Does this hand a value from one stage to another? → Is it immutable, and when is it resolved (§2.2)?
4. Does this add defensive code (fallback, rollback, sweep, compat branch)? → Why can't the case be removed by structure instead? Does it replace the wrong structure at its owner and remove the old path in the same change (P5)?
5. Does this add a mode, flag or special case to an existing path (an `if backend == …`, an option only one caller uses, an exception or allow-list)? → Why can't the variation live in its own implementation behind the owner's interface, chosen once at composition, so the shared path stays free of cases? A component that keeps growing cases to support "this and that too" is the wrong structure: split it at the owner instead of adding the next case.
6. Does a table in this document change? → Update the document in the same PR.

## 10. References
- Google AIP-122 Resource names: <https://google.aip.dev/122>
- Vaughn Vernon, Effective Aggregate Design (Part II): <https://www.dddcommunity.org/wp-content/uploads/files/pdf_articles/Vernon_2011_2.pdf>; summary: <https://www.infoq.com/news/2014/12/aggregates-ddd>
- John Ousterhout, A Philosophy of Software Design — course notes: <https://web.stanford.edu/~ouster/cgi-bin/cs190-winter21/lecture.php?topic=bookReview>
- Organizing a Go module: <https://go.dev/doc/modules/layout>
- Kubeflow Pipelines multi-user isolation: <https://www.kubeflow.org/docs/components/pipelines/multi-user/>; multi-tenancy: <https://kubeflow.org/docs/concepts/multi-tenancy/overview>
- KServe storage: <https://kserve.github.io/website/docs/model-serving/storage/overview>
- SageMaker execution roles: <https://docs.aws.amazon.com/sagemaker/latest/dg/sagemaker-roles.html>; training storage paths: <https://docs.aws.amazon.com/sagemaker/latest/dg/model-train-storage.html>
- BentoML: <https://docs.bentoml.com/en/v1.1.11/overview/what-is-bentoml.html>
