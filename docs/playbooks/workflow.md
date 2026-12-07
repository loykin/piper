# Workflow

> Read this when: starting any task, delegating work, or deciding whether a
> change is done.
> Parent: [architecture/README.md](../architecture/README.md)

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
- The coordinator starts from the
  [architecture README](../architecture/README.md) and works at its L0–L1
  levels; implementers work from the node and leaves their brief names.

## Design before implementation

For work that needs a design doc ([criteria](../design/README.md#when-a-design-doc-is-required)):

1. The coordinator writes or reviews the design doc against
   [components.md](../architecture/components.md), the
   [principles](../architecture/overview.md#1-principles-and-sources) and the
   [ADRs](../decisions/README.md) before briefing anyone. A change replaces a
   wrong structure at its owner and removes the old path in the same change;
   it does not layer on top of it
   ([overview P5](../architecture/overview.md#1-principles-and-sources)).
2. Every implementer brief links the design doc.
3. If implementation changes an owner or a contract, components.md and the
   affected playbooks change in the same change, and the design doc keeps
   only status and rationale ([design/README.md](../design/README.md)).

## Implementer brief

Each brief names:

- [ ] Files or area, and which files are off limits (another implementer's).
- [ ] The design doc, if there is one.
- [ ] The L1 node(s) in [components.md](../architecture/components.md) and
      the state it may write there.
- [ ] Contracts touched ([components.md#contracts](../architecture/components.md#contracts)).
- [ ] The playbooks (L2 leaves) it must follow.
- [ ] What done looks like: behavior, tests to add, suites to run
      ([backend](backend/testing.md), [frontend](frontend/testing.md)).

## Before signing off

A feature or fix counts as verified only after the
[adversarial QA playbook](qa/adversarial-qa.md); its
[sign-off criteria](qa/adversarial-qa.md#sign-off-criteria) are the
definition. Working notes go under `.working/`; see
[docs/README.md](../README.md) rule 5.

A batch of work that changed user-visible flows (screens, navigation,
setup or configuration steps) ends with the
[usability check](qa/usability.md#when-to-run-it): the agent walkthrough at
the end of every such batch, the human test before a release.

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
