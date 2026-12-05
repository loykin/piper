# 0001. Each installation drives one runtime in-process; no worker tunnel

- Status: Accepted
- Date: 2026-08-12

## Context

Piper used to have a master/worker split: a worker registry, a gRPC tunnel,
placement by label, leases and heartbeats, and remote dispatch. In the review
rounds that preceded this decision, a large share of the bugs fixed existed
only because there were several dispatch candidates. Examples include parallel
root steps dispatching before binding finished, a stored worker binding
ignored during restart recovery, a router capacity leak on a cancelled
waiter, and a cancel/SendRPC race.

The need for a tunnel differed by runtime. k8s and docker already have native
APIs the server can call directly. Only remote baremetal hosts would need a
remote execution channel.

## Decision

Each installation chooses exactly one `runtime.type` (`k8s`, `docker` or
`baremetal`). The server drives that runtime directly and in-process. There is
no worker process, no worker tunnel and no placement among candidates.
`runtime.type` is required, with no empty fallback.

## Alternatives considered

- **Keep the full N-worker layer** (registry, router, placement, ambiguity
  handling). Rejected: it was the main source of distributed-state bugs for a
  usage model the product does not need yet.
- **Direct calls for k8s/docker plus a tunnel for remote baremetal only.**
  Rejected for now: the product was still in development, so the remote
  baremetal case was not worth its cost. Reconsider it if remote baremetal
  execution is needed again; only baremetal lacks a native remote API.

## Consequences

- `internal/grpcagent`, the remote worker, the worker CLI and
  `WorkerPodPolicy` were removed. `internal/agent` lost its registry, router,
  handler and pod-policy code; the package remains only for the shared
  capacity-refusal error (`BusyError`) and the log-push method name used by
  the in-process backends. The multi-worker QA requirement was dropped from
  the QA playbook.
- `placement.worker` and `placement.label` are rejected (strict manifest
  decoding). `placement.runtime` must be empty or equal the configured
  runtime.
  See [runtime-drivers](../playbooks/backend/runtime-drivers.md).
- Running more than one runtime means running more than one installation.
- Workloads on k8s and docker still call back to the server's `/store` for
  artifacts. That is the one outbound path. See
  [execution model](../architecture/execution-model.md) and the
  [storage playbook](../playbooks/backend/storage.md).
