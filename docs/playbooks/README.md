# Playbooks

Rules for changing Piper, one file per area. Each file starts with a
`> Read this when:` line and a `> Parent:` line naming its node in
[components.md](../architecture/components.md). Playbooks are the leaves of the
documentation tree: a playbook refines its parent node, and when they
disagree the parent wins (see [docs/README.md](../README.md) rule 1).

| Playbook | Read this when |
|---|---|
| [workflow](workflow.md) | Starting any task, delegating work, or deciding whether a change is done |
| [backend/](backend/README.md) | Changing Go code; the folder README lists one playbook per area |
| [frontend/](frontend/README.md) | Changing `frontend/`; the folder README lists one playbook per area |
| [qa/adversarial-qa](qa/adversarial-qa.md) | Signing off a feature or fix, or doing a pre-release QA pass |
| [qa/usability](qa/usability.md) | A batch that changed user-visible flows is finished, or preparing a release |
