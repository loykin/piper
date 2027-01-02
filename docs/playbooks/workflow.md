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

## Fixing a bug

Top-down, always in this order. Do not start at the line that shows the
symptom.

1. **Purpose**: say in one line what the user expects the feature to do.
2. **Owner**: find the node in [components.md](../architecture/components.md)
   that does this, what state it alone writes and what it must not do.
3. **Path**: follow the whole flow through its owners in the code, and look
   for a second owner, a second path or code that never runs.
4. **Fix** at the owner by removing what does not belong. If the map and the
   code disagree, settle the owner in the document first.

A fix that names no owner, or sits where the symptom is and not at the owner,
is not reviewed further.

## Reviewing a change

One question comes first, and it is asked **before a finding is reported,
proposed or delegated**, not only on the finished diff:

**Does this add on, or does it take away?** The answer is to do nothing or to
remove the cause. Adding (a guard, id, flag, retry, record, persistence, limit)
needs the user's yes first ([overview P5](../architecture/overview.md#1-principles-and-sources)).
Every finding, from QA, a review, an implementer or the coordinator, passes this:

- No normal use breaks and no stored data is lost or wrong → not a finding.
  In-memory state that ends with the process, a documented limit and a policy
  choice are accepted behaviour; leave them out of the backlog and the report.
- It does break something → name the cause in the code and what gets deleted.
  Nothing to delete, or a second fix to the same mechanism → stop and ask the
  user; the mechanism or the requirement is wrong.

Then, on the diff:

1. **Does every value make a clean round trip?** For each field a response changes, trace where the UI or API clients send it back (edit forms, resubmit, copy). A value that cannot come back unchanged is a structure problem.
2. **What do comparable tools do?** For a rule with an established convention (secrets, data exposure, API shape, auth), name the convention, e.g. Kubernetes or GitHub Actions, and follow it, or record why not in an ADR. "Security" alone is not a reason.

A rule the user decided earlier is still checked against these. If it fails one, take it back to the user with the finding; don't patch around it.

## Commit review

**Agents must perform this second pass even when no commit is requested.**
In that case review the working diff and new files without staging them.
Before editing, run `node scripts/review.mjs guides <planned paths>` to find
the affected areas. Follow the paths in the code even if the guide misses one.

1. Re-read the request and the actual change without relying on the author's
   summary. Trace one input through the owner in [components](../architecture/components.md)
   to a reader outside the change. Inspect deleted tests and alternative entry
   points. What assumption did the first pass leave unchecked?
2. Try to remove the most questionable addition. Explain which concrete
   behavior would break. Look for another owner, a redundant flag, retry,
   special case or fallback. Apply [the subtraction rule](#reviewing-a-change)
   before proposing more code.
3. Predict a counterexample, then try it. For example, delay one upload until a
   second has succeeded, fail the first and read back the second. For a model
   refresh, let the older download finish last and check what both services
   read. Follow failures through cleanup and retry, including state owned by
   other users. For a bug, compare old and new behavior on the same input.
4. Correct findings within scope and repeat. Report untested cases and open
   risks. If a test cannot run, name the missing environment, trace a specific
   case in code and label it unexecuted. Never invent a result.

### When a commit is requested

The [pre-commit hook](../../.githooks/pre-commit) checks the evidence for the
exact Git index. Enable it per the [development instructions](../../README.md#development).
If another tool manages hooks, preserve it and chain the verification command.
Agents must verify even in clones without an active hook.

1. Stage only the intended changes. Review `git diff --cached`, including
   removals and moves. If unstaged edits affected your experiment, repeat it
   against the staged files or state the limitation.
2. Run `node scripts/review.mjs prepare`. Answer the generated questions in
   the ignored `.working/commit-review.md`. Keep each answer on one line.
   Start with a repository path in backticks. Use the actual scope, never
   paste secrets, and explain any inapplicable part of a question.
   - `scope` cites a changed file. Area questions cite a file in that area.
   - `simplify` quotes a short added or removed fragment in backticks.
   - `impact` quotes a caller or neighbor in backticks. It must exist both
     before and after the change, except on an initial commit.
   - `challenge` records the scenario, prediction and observation separated
     by `=>`. Identify the experiment or trace and the observable result.
3. Leave `Decision: hold` while a defect is unresolved. Set `Decision: ready`
   after the second pass. Run `node scripts/review.mjs verify` before committing.
   If HEAD or the staged tree changes, re-read the diff and use
   `prepare --replace` to replace the previous notes. Git runs verification
   again at commit time.

**A blocked commit requires review.** Without explicit user authorization
for that commit, agents must never use `--no-verify`, `-n`, disable or redirect
hooks, weaken checks or tests, or use a different commit path to evade review.
A human can deliberately skip the local hook with `git commit --no-verify`.
That also skips other applicable verification hooks.

The hook validates the snapshot and supporting references. It cannot judge
the reasoning or certify test results. It calls no AI service and runs no CI
suite. Exercise it with `node --test scripts/review.test.mjs`.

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
