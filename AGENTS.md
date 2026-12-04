# Piper — Agent Guide Index

Piper is a Go pipeline-orchestration server with a React frontend embedded in
the same binary. Each installation owns exactly one execution runtime
(`baremetal`, `docker`, or `k8s`) and drives it directly, in-process — there
is no worker process and no worker tunnel.

This file only indexes the docs. Do not duplicate their content here. How
`docs/` is organized, and where new text belongs, is in `docs/README.md`.

- **Architecture** (data ownership, storage keys, what workloads receive,
  hand-offs between notebook → template → run → serving): read
  `docs/architecture/overview.md` before any change that adds data, passes
  anything to a workload, crosses modules, or adds fallback/rollback/compat
  code. Answer its change checklist (§9) in the PR description.
- **Backend work** (Go code, server, scheduler, etc.): open
  `docs/playbooks/backend/README.md` and read the playbooks for the areas you
  are changing before making changes.
- **Frontend work** (anything under `frontend/`): open
  `docs/playbooks/frontend/README.md` and read the playbooks for the areas you
  are changing before making changes.
- **Decisions**: before reversing or working around a past choice, read
  `docs/decisions/`. A new choice between real alternatives gets a new ADR.
- **Before signing off** any feature or fix as verified: follow
  `docs/playbooks/qa/adversarial-qa.md`. Unit/e2e tests and a single manual
  smoke test do not satisfy this — the playbook specifically requires
  exercising each `runtime.type` (`baremetal`, `docker`, `k8s`) as its own
  separately configured instance, submitting through the real rendered UI
  forms rather than hand-built API payloads, and cross-checking server logs
  rather than trusting API success responses alone.
- **Working notes** (QA reports, reviews, plans, scratch docs): write them
  under `.working/` (gitignored), never under `docs/` or the repo root.

## Cross-Role Integration Review

Before reporting a change that touches more than one role's area as done:

1. Re-check every touched path against the owning playbooks
   (`docs/playbooks/frontend/` and/or `docs/playbooks/backend/`) for
   compliance — don't assume it still matches after edits.
2. If the change is user-visible, verify it with
   `docs/playbooks/qa/adversarial-qa.md`.
3. If either step surfaces a violation or gap, write it up as an audit
   finding and fix it before reporting completion — do not report "done"
   with known drift outstanding.
4. If a change breaks a documented rule on purpose, update that document (and
   add an ADR if it reverses a decision) in the same change.
