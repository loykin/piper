# Experiment comparison and sweep authoring

> Status: Partially implemented (step inputs, comparison controls, Sweep editing and charts)

## Rationale

The same blank rate can mean 0.1 in train and 0.2 in evaluate. The run's
stored definition preserves both defaults even if someone edits the
template later. Sorting can also move the baseline to a different row.
Charts have a page of their own because a panel is too narrow for more than
six runs beside their table; the panel stays for a quick look and links to it.
Parallel coordinates, parameter importance and a dashboard builder were left out.
See [run inputs](../playbooks/backend/pipelines.md#stored-pipelines-and-templates),
[comparison](../architecture/components.md#ui) and
[Sweep editing](../playbooks/frontend/forms.md) for the implemented rules.

## Remaining proposals and alternatives

- Optional trial labels belong to the project run. If accepted, carry a
  name beside params through SweepTrial and StartSweep to the run row and
  Run response. Add new migrations for both databases (ADR 0014). A label
  need not be unique. Do not inject it as a training parameter. Decide
  whether a rerun copies the label before changing persistence.
- Value lists generate the existing trials draft in TrialsEditor. Preview
  counts before expansion. Varying one key at a time sums list lengths,
  a Cartesian product multiplies them. Both submit the existing ordered
  runs array. Decide a server-wide sweep bound before automatic expansion.

## Proposed changes and verification

- Labels would extend [template](../architecture/components.md#pipelines-templates)
  requests and [lifecycle](../architecture/components.md#pipelines-lifecycle)
  responses in [OpenAPI](../reference/openapi.yaml). Keep labels on the
  project run under the existing viewer and member permissions, including
  remote Member access. Existing rows have no label. Run deletion and TTL
  remove it. Verify both [store](../architecture/components.md#store)
  migrations, cross-project isolation, retries and reruns.
- Value lists would reuse the UI draft.
  Test counts before allocating combinations, direct API requests over
  the agreed limit.
  Verify the rendered flows on all runtimes. No new workload inputs,
  credentials, artifact storage, recovery path or status writers are needed.
