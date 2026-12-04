# Workflow

> Read this when: starting any task, delegating work, or deciding whether a
> change is done.

## Working mode: coordinator and implementers

Keep the main session's context for coordination so it stays coherent over
long work.

- **Implementers (subagents)** make the changes: code, refactors, doc
  rewrites. Each gets a brief that names its files, the playbooks it must
  follow, and what done looks like. Split the work so no two implementers
  touch the same files at once.
- **The coordinator (main session)** plans and splits the work and reviews
  every returned diff against the playbooks. It runs the verification itself:
  build, tests, the golden e2e when relevant, and the
  [adversarial QA playbook](qa/adversarial-qa.md). An implementer's report is
  not evidence. Check the diff and the test output.
- When an implementer works in a separate worktree, confirm its base commit
  before it starts and the merge-base after. Bring the result back by
  cherry-pick, and rebuild generated artifacts from the merged source.
- Commits and pushes happen only when the user asks.

## Before signing off

A feature or fix counts as verified only after the
[adversarial QA playbook](qa/adversarial-qa.md). Unit/e2e tests and one manual
smoke test do not satisfy it. The playbook requires:

- exercising each `runtime.type` (`baremetal`, `docker`, `k8s`) as its own
  separately configured instance,
- submitting through the real rendered UI forms, not hand-built API payloads,
- cross-checking server logs, not trusting API success responses alone.

Write QA notes under `.working/qa/`; see [docs/README.md](../README.md) rule 5.

## Cross-role integration review

Before reporting a change that touches both backend and frontend as done:

1. Re-check every touched path against the owning playbooks
   ([backend](backend/README.md), [frontend](frontend/README.md)). Don't
   assume it still matches after edits.
2. If the change is user-visible, verify it with the
   [adversarial QA playbook](qa/adversarial-qa.md).
3. If either step surfaces a violation or gap, fix it before reporting
   completion. Do not report "done" with known drift outstanding.
4. If a change breaks a documented rule on purpose, update that document in
   the same change, and add an ADR if it reverses a decision.
