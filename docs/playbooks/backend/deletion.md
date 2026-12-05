# Deletion and Retention

> Read this when: adding a delete path, a `deleted_at` column, an FK, or a retention job.
> Parent: [components.md#retention-deletion](../../architecture/components.md#retention-deletion)

Piper does not use `deleted_at` soft-delete as a general pattern, and new
work should not introduce one
([ADR 0002](../../decisions/0002-no-general-soft-delete.md)). The schema has exactly one `deleted_at`
column (`mlflow_integrations`), and it exists for a narrow, local reason:
`mlflow_experiment_links`/`mlflow_run_links` reference the integration row
through a composite FK, and hard-deleting it would CASCADE-wipe their
mapping history — the column is an FK-anchor-preservation trick, not
evidence of a repo-wide "keep everything for undo/audit" philosophy. Do not
reach for it just because a resource "feels like" it should be recoverable.

When a resource's data must survive the deletion of something else it
normally belongs to, the established fix is to **drop the FK and treat the
parent id as a plain tag**, not add a `deleted_at` flag:
`internal/store/migrations/sqlite/00047_history_drop_project_fk.sql` did
exactly this for `notebook_history`/`service_history` — they have no FK to
`projects(id)` at all, and `internal/retention`'s TTL jobs are their only
lifecycle policy, independent of whether the project they reference still
exists.

When a resource has no independent reason to survive at all, prefer
removing the ability to delete it manually over adding a soft-delete escape
hatch. Runs, notebook history and serving history have no manual delete
route; their lifecycle is governed solely by automatic retention. Before adding
`deleted_at` to a table, check whether the actual requirement is "another
table's FK needs this row to keep existing" (soft-delete fits) or "this data
should outlive a different parent resource" (drop that FK instead) or
"nothing needs this to be deletable by a user at all" (remove the delete
path, lean on retention).
