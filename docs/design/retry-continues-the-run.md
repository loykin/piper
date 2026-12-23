# Retry continues the run

> Status: Implemented. The tree holds the lasting rules:
> [pipelines#retry-and-rerun](../playbooks/backend/pipelines.md#retry-and-rerun),
> [components#pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle),
> [components#pipelines-queue](../architecture/components.md#pipelines-queue)
> and [openapi.yaml](../reference/openapi.yaml). This doc keeps only why.

## Problem

What a user expects:

- **Retry**: continue this run from where it failed.
- **Rerun**: start the same thing again from the beginning.

Rerun started a new run, which is right. Retry did too, which was not: it
created a new run holding only the failed step, as did `failed_only` on Rerun.
The model in [overview §2](../architecture/overview.md#2-data-model--who-owns-what)
is `Run ─ Step ─ Attempt ─ Artifact`: another try is an attempt of a step, not
another run. So:

- A step with `inputs` always failed on Retry: it looked for the upstream
  artifact under the new run's id.
- Steps skipped because of the failure never ran.
- The new run lost its scheduled date, interval end, experiment and schedule.

Two defects of the same kind, a run rebuilt from less than its record: after a
server restart a step that had already failed was dispatched again as attempt 1,
and `PIPER_DATA_INTERVAL_END` was not on the run record, so Rerun and recovery
lost it.

## Non-goals

- Retrying one of several failed steps and leaving the others failed.
- Retrying a canceled or successful run, or editing the YAML or parameters
  before a retry. Rerun or a new run covers these.
- A history of ended attempts. The step keeps its count, as automatic retries
  do.

## Why this way

- Reopening the run and continuing it through the restart path copies nothing,
  so nothing can be missed, and leaves no second path to keep in step.
- The attempt number continues because starting again at 1 reuses the runtime
  key: the prototype got the previous attempt's stored failure back without
  running the step.
- The interval end is stored because it cannot be computed later. A tick that
  fires late covers the time up to the next tick after it fired, and the
  schedule may have changed.
- Rerun does not keep `schedule_id`: a person started it, and it would use up
  the schedule's `max_runs`.

## Accepted consequences

- Notifications, `OnRunEnd` and alert rules fire at every end, so again after a
  retry. `on_success.deploy` runs when the retried run succeeds.
- The same MLflow run goes from FAILED to FINISHED; while the retry runs it
  still says FAILED.
- `started_at` stays, so the run's duration includes the time between the
  failure and the retry. A step's attempts share one log.
- If `artifact_ttl` has removed an upstream artifact, the step fails naming it,
  and Rerun is the way.

## Alternatives

- **Keep the new run and copy the missing values.** Artifacts would need
  copying or a pointer to the old run as well, and every later value would have
  to be remembered again.
- **Remove `PIPER_DATA_INTERVAL_END`.** No column, but pipelines that process
  data by period would have to work out its end themselves.
