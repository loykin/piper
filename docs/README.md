# Piper Documentation

This directory is organized with [Diátaxis](https://diataxis.fr/) (explanation,
how-to, reference) plus [Architecture Decision Records](https://adr.github.io/)
for decisions. Each kind of document has one home. Put new text in the folder
whose question it answers.

| Folder | Kind | Answers | Changes when |
|---|---|---|---|
| [`architecture/`](architecture/) | Explanation | How is the system shaped, and why? Who owns which data? | The structure changes |
| [`playbooks/`](playbooks/) | How-to | When I change X, which rules must the code follow? | A coding rule is added, changed or removed |
| [`decisions/`](decisions/) | ADR | What did we decide, when, and what did we give up? | Never edited after acceptance; superseded by a new ADR |
| [`design/`](design/) | Feature design | How does feature X work end to end? | The feature is designed, built or reworked |
| [`reference/`](reference/) | Reference | What is the exact contract? | The API changes (same PR as the code) |

## Where to start

- **Architecture**: [overview](architecture/overview.md) covers data ownership,
  storage keys, what workloads receive and the hand-offs between stages.
  [Execution model](architecture/execution-model.md) explains why there is no
  worker and who owns run state.
- **Any task**: [workflow](playbooks/workflow.md) covers working mode, sign-off and
  cross-role review.
- **Backend change**: [backend playbooks](playbooks/backend/README.md).
- **Frontend change**: [frontend playbooks](playbooks/frontend/README.md).
- **Before signing off**: [adversarial QA playbook](playbooks/qa/adversarial-qa.md).
- **API contract**: [openapi.yaml](reference/openapi.yaml).

## Rules for this directory

1. **One home per fact.** If two documents would state the same rule, keep it
   in one and link to it from the other. When they disagree, the precedence is
   `decisions/` > `architecture/` > `playbooks/` > `design/`. Fix the loser in
   the same change.
2. **Playbooks are rules.** Write each one as "do / don't, because", with the
   code location that carries it. One file per area. Every file starts with a
   `> Read this when:` line, and its folder `README.md` lists it. A rule that
   can be checked by a test or lint should name that check.
3. **Decisions are ADRs.** A choice between real alternatives that constrains
   later work (removing a subsystem, picking one model over another) gets a
   numbered ADR in `decisions/`. Use the [template](decisions/README.md#template).
   Don't edit an accepted ADR's decision; write a new one that supersedes it.
4. **Design docs carry a status line**: `Proposed`, `Implemented`, or
   `Superseded by …`. Once implemented, the code and the playbooks win where
   they differ. Move lasting rules out of the design doc into a playbook.
5. **No working notes.** QA reports, reviews, plans and scratch docs go in
   `.working/` at the repo root, which is gitignored. Code and docs never cite
   them. A finding that must outlive the report becomes a test, a playbook
   rule or an ADR.
6. **English only.** Keep the history of how a rule came about in its ADR or
   commit message, not in the rule's text.
7. **Same PR.** A change that breaks a documented rule updates the document in
   the same PR.
