# Piper Architecture — Data Ownership and Processing Flow

> Status: Proposed target (2026-12-05). §1–§3 describe the **target** structure, not today's code; statements about the current code are labeled **Today**. §4 lists the gaps. The document becomes the accepted architecture once the decisions in §7 are made; until then, accepted ADRs in [`decisions/`](../decisions/) win where they differ.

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
| P5 | **Make the bad case impossible instead of defending against it.** No unused features, legacy-compat paths, after-the-fact sweeps, rollbacks, or status restoration. Piper is pre-release, so there is nothing to stay compatible with. | Ousterhout: "define errors out of existence"; YAGNI |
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
Target names. Today's owner of each table and key prefix: [components.md](components.md). **Today** there are no artifact or upload rows; run artifacts are stored under `{runID}/{step}/{artifact}/…`, snapshots under `snapshots/<id>/…`, and only uploads already use `projects/<p>/uploads/…` (`internal/app/storage_admin.go`).

| Object | Row lookup | Storage key |
|---|---|---|
| Run artifact | `(project, run, step, artifact)` | `projects/<p>/runs/<run>/<step>/<artifact>/…` |
| Template snapshot | `(project, snapshot)` | `projects/<p>/snapshots/<id>/…` |
| Upload | `(project, key)` | `projects/<p>/uploads/<key>` |

- Target: only one function (`objectKey(ref)`) builds storage keys. No other code assembles keys from strings. **Today:** run artifact storage keys are assembled in 8 places across 4 files (`internal/app/artifacts.go`, `internal/artifact/localresolver.go`, `pkg/pipeline/worker/agent/runner.go`, `pkg/viewer/manager.go`; about 18 places in 5 files if local workspace paths `outputDir/runID/step` are counted), and snapshot keys in 6 places across 2 files (`pkg/template/handler.go`, `internal/projectcleanup/cleanup.go`).
- Target: every repository method on a project-owned resource takes `projectID`. Another project's row reads as "not found". **Today:** `VolumeRepository.Get(id)` and `viewer.Repository.Get(id)` take only an id, and each handler compares the project itself.
- Target: deleting a project is deleting its rows plus the `projects/<p>/` prefix. There is no separate orphan cleanup. **Today:** the orphan sweep exists (R4), and notebook/serving history rows deliberately outlive their project ([ADR 0002](../decisions/0002-no-general-soft-delete.md)); that exception stays.

### 2.2 Hand-offs between stages (P2)
Target hand-offs. **Today:** a run stores its own copy of the pipeline YAML, not a template version ID (`pkg/pipeline/run/model.go`), and Restart re-resolves `run: latest` (A3).

```
Notebook ─snapshot→ TemplateVersion ─run→ Run ─outputs→ Artifact ─deploy (run pinned)→ Service
```
| Value handed off | Created when | Afterwards |
|---|---|---|
| Snapshot | Template submit | Immutable. Editing the notebook does not affect existing versions |
| TemplateVersion | Template submit | Immutable. Target: runs reference it by version ID |
| Artifact | Step success | Immutable. Owned by its Run |
| Service model | **Target: at deploy, `latest` is resolved once to a run ID and stored on the service record** | Restart, Retry and Pod recreation all use that run. A new model only comes from an explicit redeploy |

## 3. Processing structure — who goes where

### 3.1 What a workload receives
Target. **Today:** docker and k8s workloads get the `file://` → `/store` rewrite and the installation-wide workload token on the agent's argv (`--storage-token=`, A2); s3 access keys are embedded in the storage URL handed to the workload (`--storage-url=`); `/metrics` accepts the same workload token; and docker serving bind-mounts a user-supplied path for `from_uri: file://` (R2). Today's rules are in the [storage playbook](../playbooks/backend/storage.md#configuration-and-reachability).

| | baremetal | docker | k8s |
|---|---|---|---|
| Storage address | Local store path | `runtime.workload_url` + `/store` | Same |
| Storage credential | None (same trust domain, §3.3) | **Project token**: `/store` allows only `projects/<p>/` | Same |
| Credential delivery | — | 0600 task file | Secret volume |
| Inputs and outputs | `PIPER_INPUT_DIR` / `PIPER_OUTPUT_DIR`, moved by the platform (agent) | Same | Same |
| Serving model | Local store path (read) | Read-only mount of a server-chosen model directory only | Fetched from `/store` with the project token |

- Target: one function (`planAccess(workload, runtime)`) produces this whole table. It replaces the `file://` → `/store` translation copied in three places today (`internal/pipelinedispatch/docker.go`, `internal/k8sruntime/pipeline/runtime.go`, `pkg/serving/dispatch/localdriver/k8s/driver.go`).
- Target: `runtime.workload_url` and `runtime.docker.workload_url` merge into one key. **Today** they are two keys.
- Target project token: `HMAC(server key, install, project)`. Stateless, no config key. Even with an s3 backend, workloads go through `/store`; raw access keys never leave the server.
- Target: the `/metrics` scrape token is separate from the storage token.
- A workload's own credentials, requested by its owner through `options.env` (`valueFrom`), are still delivered as env.

### 3.2 No external locations
Target: workload inputs accept only the names in §2. Paths that accept raw locations (`file://`, `s3://bucket/key`, arbitrary `http(s)://`) in user specs are removed (§4 R2).
External models and data come in as uploads (`projects/<p>/uploads/…`) first. Users choose only `git` (an external repository) or `local` (a notebook snapshot) as a source. The snapshot location is an internal value recorded by the server, not a YAML field.

**Today:** serving `from_uri`, step `source: s3`/`http`, and the step field `run.snapshot_prefix` (`pkg/pipeline/spec.go`, written by the template endpoints) are all accepted user YAML.

### 3.3 Trust boundary per runtime
Target. **Today** none of the three runtimes isolates projects (A1, A2), the baremetal limit is not yet stated in the docs or the startup log, and docker serving can mount a user-supplied path (R2).

| Runtime | Cross-project isolation |
|---|---|
| baremetal | **None.** Every workload runs as the same OS user as the server. Meant for a single team; stated in the docs and the startup log |
| docker | Container + project token + server-chosen mounts only |
| k8s | Namespace + project token + Secret |

## 4. Gap against current code

### 4.1 Add (A) — missing structure; each is a confirmed defect
| ID | Change | Confirmed symptom |
|---|---|---|
| A1 | `projects/<p>/` in every storage key (§2.1) | Serving and steps read another project's data (live) |
| A2 | Project token, delivered by task file (§3.1) | A step read the installation-wide token from `/proc/1/cmdline` and read another project's file (live). Writes use the same token (code) |
| A3 | Service pins its run at deploy (§2.2) | Restart redeploys the stored YAML and re-resolves `run: latest`, so a restart alone can bring up a different model (code) |
| A4 | One `planAccess` (§3.1) | Address translation copied three times; serving input resolved differently per runtime |
| A5 | Check the artifact exists before deploy | With the built-in `LocalStore`, a wrong name fails with an unrelated error (a Docker bind-mount error, a failing process, or a later k8s init-container failure) instead of "not found" (code). With a remote store on baremetal/docker, staging already fails with "no objects found at prefix" |
| A6 | Notebook Stop keeps `failed` and its reason (same rule as serving) | Only notebook overwrites `failed` with `stopping` (code) |

### 4.2 Remove (R) — bolted-on complexity that conflicts with the principles
| ID | Target | Size | Why remove |
|---|---|---|---|
| R1 | Federation (Home/Member): `membertunnel`, `tunnelproxy`, `projectclient`, `memberclient`, `pkg/federation`, `memberclient_local.go`, related DB tables | ~4,500 lines incl. tests (~3,000 without) | Experimental per the README, yet it wraps every project request path. Its design doc (`fed.md`) is cited throughout the code but is not in the repository. P5 |
| R2 | Raw location inputs: serving `from_uri` (`file://`, `s3://`, `http(s)://`), step `source: s3`/`http`, the YAML field `snapshot_prefix` | — | `file://` on docker read the server's secrets (live). On baremetal/docker, `s3://` ignores the bucket and reads from the configured store (live); on k8s the raw URI is passed to the container as `PIPER_MODEL_DIR` unchanged. `snapshot_prefix` exposes an internal value in the user schema, so any prefix can be used as a source (code). P1, P3 |
| R3 | Storage-change detection stamps (`storage_backend`, the `storage_backend_mismatch` error code) | ~108 references + ~80-line identity computation (`storageIdentity` in `internal/app/settings.go`) | Adds a special error to every read path for the case where an admin swaps storage. Replace with a rule: "changing `storage.url` means old artifacts are gone (404)". P5 |
| R4 | After-the-fact cleanup, rollback, restoration: orphan artifact sweep (`cleanupOrphanArtifacts`), snapshot-delete rollback on failed template submit, status restore on failed serving and notebook Stop | — | With ownership in the key (A1), deleting a project or run removes everything in one step. Rollback becomes unnecessary once write order is fixed. P5. The Stop restores are enforced by tests today (`TestManagerStopRestoresObservedStateOnDriverFailure`, `TestManager_Stop_DriverFailureRestoresObservedStatus`); removing them means changing those tests and the playbooks in the same PR |
| R5 | Legacy-compat paths: `manifestmigrate` CLI (cleans worker-era `placement.worker`), the "legacy repository" layer in `internal/logstore` (doubling `pkg/statsstore`), the agent `--task` argv fallback (all three drivers already use `--task-file`), the numeric log-stream cursor (`after_id` / numeric `Last-Event-ID` in `pkg/pipeline/run/handler.go`), the `OnSuccess` alias, the unused `ctx` in `HandlerContext` | — | Pre-release; nothing to stay compatible with. P5. The `storage.yaml` startup refusal is not in this list: [ADR 0005](../decisions/0005-storage-configured-in-one-place.md) decided it, and removing it needs a superseding ADR |
| R6 | Untested storage backends `gs://`, `azblob://` (gocloud) | — | No users and no tests. Keep s3, file and the built-in store. P5 |
| R7 | Accepted-but-ignored manifest fields: `driver.docker.volumes`, `read_only`, `user`, `tmpfs`, `network_mode` are honored only by the docker notebook driver and ignored for pipeline steps and serving | — | A hidden rule. P5 |
| R8 | `pkg/` that looks public (imports `internal/` from 52 files) | — | The root package is declared the only public API, so move `pkg/` under `internal/`. P6 |

### 4.3 Keep (K) — already consistent with the principles
- One storage per installation (one `storage:` block).
- Immutable template versions + snapshots (P2). On baremetal/docker, notebook volume reads use `os.OpenRoot`, so symlinks cannot escape the volume; on k8s they go through pod exec.
- The platform moves inputs and outputs; user code sees only the designated directories (same shape as the Kubeflow launcher and SageMaker).
- Manifest and config decoders reject unknown fields. Exception: `driver.k8s.pod_template` is re-decoded non-strictly (`pkg/manifest/driver.go`).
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

## 7. Open decisions
| # | Question | Proposal |
|---|---|---|
| D1 | Remove federation now (R1)? | Yes. If needed later, redesign it on P1–P3 and put the design doc in the repo first |
| D2 | Guarantee cross-project isolation on docker/k8s in 0.0.1? | Yes (A1, A2). State that baremetal does not |
| D3 | Proxy workload traffic through `/store` with an s3 backend? | Yes. If large artifacts become a problem, change it inside `planAccess` |
| D4 | What happens to an old `data_dir`? | No compatibility. Start fresh, with no check code either (R5). The `storage.yaml` refusal stays unless an ADR supersedes ADR 0005 |

## 8. Order
Each step is its own PR and lands with its checks from §9. Removal comes first so the additions touch less code.

1. **Remove**: R1 (D1), R5, R6, R7. Mostly deletions with no behavior change.
2. **Drop raw locations**: R2. Serving takes run artifacts and uploads only; sources are `git` and `local` only.
3. **Owned names**: A1 + required `projectID` on repositories + R3, R4 (made unnecessary once ownership is in the key).
4. **Access path**: A4 (`planAccess`) + A2 (project token, file delivery).
5. **Hand-offs**: A3, A5, A6.
6. **Packages**: R8 (one mechanical move PR).
7. **Boundary e2e**: notebook → template → run → serve → same model after Restart, on all three runtimes (CI).

## 9. Keeping this document true

A document alone drifts, so each rule should get a check that fails when the rule is broken. **None of the checks below exist yet.** They are proposed and land with the §8 steps. Today CI runs only `go test`, the e2e suites, a frontend build and Playwright; there is no lint step, depguard config or PR template.

Current facts that a check will have to change:
- `pkg/pipeline/pipelinedriver/k8s/driver_test.go` asserts that the storage token **is** in the Job's argv (the opposite of the P3 check below).
- The closest existing route test is `internal/app/missing_resource_contract_test.go` (`TestMissingResourcesAreNotFound`), which walks routes with unknown ids but not with another project's ids.

| Rule | Proposed check |
|---|---|
| P1 only `objectKey` builds storage keys | Lint (grep in CI): no `"projects/"`, `"/runs/"`, `"snapshots/"` string assembly outside `objectKey` |
| P1 repositories take `projectID` | Route boundary test: for every registered `/api/projects/{p}/…` route, another project's id → 404 (generated from the router, so new routes are included automatically) |
| P2 services use the pinned run | Boundary e2e: deploy → a new run succeeds → Restart → same run ID |
| P3 workload scope | Test: project A's token on `projects/B/…` GET/PUT → 403. Docker e2e: no token in the step's argv |
| P3 no raw locations | Manifest schema test: `from_uri`, `source: s3`, `snapshot_prefix` are rejected as unknown fields |
| P4 address translation in one place | Lint: no `"/store"` assembly outside `planAccess` |
| P5 no legacy paths or sweeps | Change checklist item 4 below |
| P6 package direction | Lint (depguard): no `pkg/` directory; domain packages do not import runtime drivers |

Change checklist (answer in the backend PR description; a process step, not enforced by a template):
1. Does this add data? → What is its owning parent and name (§2.1)?
2. Does this pass anything new to a workload? → Which cell of the §3.1 table, and does it go through `planAccess`?
3. Does this hand a value from one stage to another? → Is it immutable, and when is it resolved (§2.2)?
4. Does this add defensive code (fallback, rollback, sweep, compat branch)? → Why can't the case be removed by structure instead?
5. Does a table in this document change? → Update the document in the same PR.

## 10. References
- Google AIP-122 Resource names: <https://google.aip.dev/122>
- Vaughn Vernon, Effective Aggregate Design (Part II): <https://www.dddcommunity.org/wp-content/uploads/files/pdf_articles/Vernon_2011_2.pdf>; summary: <https://www.infoq.com/news/2014/12/aggregates-ddd>
- John Ousterhout, A Philosophy of Software Design — course notes: <https://web.stanford.edu/~ouster/cgi-bin/cs190-winter21/lecture.php?topic=bookReview>
- Organizing a Go module: <https://go.dev/doc/modules/layout>
- Kubeflow Pipelines multi-user isolation: <https://www.kubeflow.org/docs/components/pipelines/multi-user/>; multi-tenancy: <https://kubeflow.org/docs/concepts/multi-tenancy/overview>
- KServe storage: <https://kserve.github.io/website/docs/model-serving/storage/overview>
- SageMaker execution roles: <https://docs.aws.amazon.com/sagemaker/latest/dg/sagemaker-roles.html>; training storage paths: <https://docs.aws.amazon.com/sagemaker/latest/dg/model-train-storage.html>
- BentoML: <https://docs.bentoml.com/en/v1.1.11/overview/what-is-bentoml.html>
