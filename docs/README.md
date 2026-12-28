# Piper Documentation

This directory is organized with [Diátaxis](https://diataxis.fr/) (explanation,
how-to, reference) plus [Architecture Decision Records](https://adr.github.io/)
for decisions. Each kind of document has one home. Put new text in the folder
whose question it answers.

| Folder | Kind | Answers | Changes when |
|---|---|---|---|
| [`guide/`](guide/) | How-to for users | How do I use feature X of Piper? | What a user writes or sees changes; its manifests are files in `examples/guide`, which CI runs |
| [`architecture/`](architecture/) | Explanation | How is the system shaped, and why? Which component owns which state and contract? | The structure, an owner or a contract changes |
| [`playbooks/`](playbooks/) | How-to | When I change X, which rules must the code follow? | A coding rule is added, changed or removed |
| [`decisions/`](decisions/) | ADR | What did we decide, when, and what did we give up? | Never edited after acceptance; superseded by a new ADR |
| [`design/`](design/) | Change request | What change is proposed to which nodes and playbooks, and why? | A feature is designed; on implementation its content moves into the tree |
| [`reference/`](reference/) | Reference | What is the exact contract? | The API changes (same PR as the code) |

## Where to start

- **Coordinator, or deciding where a change belongs**:
  [architecture README](architecture/README.md), the root of the document
  tree. It links to [components](architecture/components.md) (who owns what,
  contracts, cross-cutting concerns), the [overview](architecture/overview.md)
  (principles and target) and the [execution model](architecture/execution-model.md).
- **Any task**: [workflow](playbooks/workflow.md) covers working mode, design
  before implementation, implementer briefs, sign-off and cross-role review.
- **Designing a feature that adds state, crosses components or changes a
  contract**: [design docs](design/README.md).
- **Backend change**: [backend playbooks](playbooks/backend/README.md).
- **Frontend change**: [frontend playbooks](playbooks/frontend/README.md).
- **Before signing off**: [adversarial QA playbook](playbooks/qa/adversarial-qa.md).
- **End of a batch that changed UI flows, or before a release**:
  [usability playbook](playbooks/qa/usability.md).
- **API contract**: [openapi.yaml](reference/openapi.yaml).

## Rules for this directory

1. **One home per fact, in one tree.** The documents form a drill-down
   tree ([architecture README](architecture/README.md#documentation-tree)):
   the architecture README, overview and execution model at the root, the
   [components](architecture/components.md) nodes below it, and the
   playbooks as leaves, each naming its parent node. A child refines its
   parent; when they disagree, the parent wins. Accepted ADRs sit above the
   whole tree. To change a parent's rule, edit the parent first (and write a
   superseding ADR if it reverses a decision), then the children, in the same
   change. If two documents would state the same rule, keep it in one and
   link to it from the other.
2. **Playbooks are rules.** Write each one as "do / don't, because", with the
   code location that carries it. One file per area. Every file starts with a
   `> Read this when:` line followed by a `> Parent:` line naming its
   [components](architecture/components.md) node, and its folder `README.md`
   lists it. A rule that
   can be checked by a test or lint should name that check.
3. **Decisions are ADRs.** A choice between real alternatives that constrains
   later work (removing a subsystem, picking one model over another) gets a
   numbered ADR in `decisions/`. Use the [template](decisions/README.md#template).
   Don't edit an accepted ADR's decision; write a new one that supersedes it.
4. **Design docs are change requests against the tree**, not a second
   source of truth ([design/README.md](design/README.md)). Each carries a
   status line: `Proposed`, `Partially implemented`, `Implemented`, or
   `Superseded by …`. When implemented, its lasting content moves into the
   component nodes and playbooks it names, in the same change.
5. **No working notes.** QA reports, reviews, plans and scratch docs go in
   `.working/` at the repo root, which is gitignored. Code and docs never cite
   them. A finding that must outlive the report becomes a test, a playbook
   rule or an ADR.
6. **English only.** Keep the history of how a rule came about in its ADR or
   commit message, not in the rule's text.
7. **Same PR.** A change that breaks a documented rule updates the document in
   the same PR.
