# Piper — Agent Guide Index

Piper is a Go pipeline-orchestration server with a React frontend embedded in
the same binary. Each installation drives exactly one runtime (`baremetal`,
`docker` or `k8s`) in-process.

This file only points into `docs/`. Keep rules there, not here.
`docs/README.md` explains the layout and where new text belongs.

| Before you… | Read |
|---|---|
| Work as the main/coordinator session, or decide where a change belongs | `docs/architecture/README.md` |
| Design a feature or change that adds state, crosses components or changes a contract | `docs/design/README.md` and `docs/architecture/components.md` |
| Fix a bug | `docs/architecture/components.md` (whose job is it?), then `docs/playbooks/workflow.md` "Fixing a bug" |
| Start any task, delegate, call a change done, or look for open work | `docs/playbooks/workflow.md` |
| Review your own changes, prepare a commit or respond to a blocked commit | `docs/playbooks/workflow.md` "Commit review" |
| Add data, pass anything to a workload, cross modules, add fallback/compat code, or add a mode or special case to an existing path | `docs/architecture/overview.md` (answer its §9 checklist in the PR) |
| Change Go code | `docs/playbooks/backend/README.md`, then the playbooks for your area |
| Change `frontend/` | `docs/playbooks/frontend/README.md`, then the playbooks for your area |
| Reverse or work around a past choice | `docs/decisions/` |
| Sign off a feature or fix | `docs/playbooks/qa/adversarial-qa.md` |
| Finish a batch that changed user-visible flows, or prepare a release | `docs/playbooks/qa/usability.md` |

Working notes (QA reports, reviews, plans, scratch) go in `.working/`
(gitignored), never in `docs/` or the repo root.
