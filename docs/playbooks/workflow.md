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

- [ ] A first step, before any code: find every existing implementation of
      the concept the change touches (the same check, client, page shape,
      response, config key, history or diagnostic) and report them. The
      change extends or replaces that owner; it does not add a second one.
      A comment that justifies a copy ("kept separate because X is
      unexported") is a finding, not a reason.
- [ ] Files or area, and which files are off limits (another implementer's).
- [ ] The design doc, if there is one.
- [ ] The L1 node(s) in [components.md](../architecture/components.md) and
      the state it may write there.
- [ ] Contracts touched ([components.md#contracts](../architecture/components.md#contracts)).
- [ ] The playbooks (L2 leaves) it must follow.
- [ ] The original problem in one line, the simplest change that removes it,
      and what gets deleted. The user sees these before coding starts; a
      change larger than the simplest one needs their approval first.
- [ ] What done looks like: behavior, tests to add, suites to run
      ([backend](backend/testing.md), [frontend](frontend/testing.md)).

## Definition of done

A change is done only when the system, not just the diff, is in the
intended state:

1. **One owner.** The concept it touches has one implementation left in the
   codebase, and the old path is deleted in the same change
   ([overview P5](../architecture/overview.md#1-principles-and-sources),
   §9 checklist).
2. **The whole flow.** A user-visible feature has its screen, API, docs and
   e2e. An API with no screen, or a screen with no way in, is not done.
3. **Rules are checked, not only written.** When the change establishes or
   relies on a structural rule that a script or test can check (an owner
   package, a forbidden import, a contract), it adds that check to
   `make lint` or the tests. A rule that exists only in a document comes
   back.
4. **Verified.** The suites for the touched area and the sign-off below
   passed, run by the coordinator.

### Open work

All known open work (findings from QA, reviews, audits and usability
checks, and decisions waiting on the user) lives in one list,
`.working/backlog.md`. A finding that is not fixed in the same change goes
there, not only into its report. An item closes with the commit that meets
the definition of done above. Finishing the list comes before new features.

## Reviewing a change

The coordinator's review asks these before looking at code quality:

1. **Does a fix add a guard against something Piper itself produced?** Examples: refusing input that holds a marker the server wrote, or a check that undoes another change. If so, the earlier rule is wrong. Go back and change that rule at its owner; do not keep the guard ([overview P5](../architecture/overview.md#1-principles-and-sources)).
2. **Does every value make a clean round trip?** For each field a response changes, trace where the UI or API clients send it back (edit forms, resubmit, copy). A value that cannot come back unchanged is a structure problem.
3. **What do comparable tools do?** For a rule with an established convention (secrets, data exposure, API shape, auth), name the convention, e.g. Kubernetes or GitHub Actions, and follow it, or record why not in an ADR. "Security" alone is not a reason.

4. **Is this the second fix for the same mechanism?** When a finding lands on code that was already corrected once, stop fixing. Ask what the mechanism is for and whether a simpler one, or dropping the requirement, removes the whole class. Adding an id, a flag, a mapping or a settle step so that the mechanism guesses better is a patch, whatever the tests say. Report it to the user before any further fix.
5. **Did the fix grow the requirement?** Restate the original finding in one line and drop everything the fix does beyond it.

A rule the user decided earlier is still checked against these. If it fails one, take it back to the user with the finding; don't patch around it.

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
