# 0002. No general soft-delete; drop the FK or rely on retention instead

- Status: Accepted
- Date: 2026-09-12

## Context

`mlflow_integrations` gained a `deleted_at` column (2026-08-29) because
hard-deleting an integration cascaded through a composite FK and erased its
experiment/run mapping history. That one column risked being read as a
repo-wide "keep everything for undo/audit" pattern. Then notebook and serving
history needed to outlive the project they referenced.

## Decision

`deleted_at` is not a general pattern. When data must outlive a resource it
normally belongs to, drop the FK and keep the parent ID as a plain value
(`00047_history_drop_project_fk`). When nothing needs a user to delete
something, remove the manual delete path and let retention govern the
lifecycle.

## Alternatives considered

- **Soft-delete everywhere.** Rejected: every query must then filter
  tombstones, uniqueness becomes conditional, and nothing in the product
  needs undo.
- **Soft-delete per table as needed.** Rejected: it spreads the cost above
  for requirements that dropping an FK or relying on retention meets more
  simply.

## Consequences

- `mlflow_integrations.deleted_at` stays as the only exception, as an
  FK-anchor trick.
- Pipeline run history lost its manual delete button to match notebook and
  serving history.
- Rules: [deletion playbook](../playbooks/backend/deletion.md).
