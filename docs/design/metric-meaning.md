# What a metric means, and several metrics in one bar

> Status: Implemented

## Problem

A metric is a name and a number. Somebody who did not write the step cannot tell
whether 0.31 is a ratio or a count, or which end of it is good; the page guessed
that from the name, and an agent over MCP was told nothing. Bars showed no
values. Five shares that add up to 100% needed five charts.

## Non-goals

- Metrics stay a name and a number where they are stored: no unit, no category.
- Whether every run must declare the same metrics. Runs of one experiment can come
  from different versions.
- Charts from a table a step wrote. The saved form has room for them (below).

## Design

`spec.metrics` of a pipeline is a list: `name`, `label`, `description`, `unit`,
`goal`. It is a list and not a map like `spec.parameters`, because its order is
the order of the columns and charts. `name` is a metric's name in every step, or
`step/name` for one step, which wins. Nothing is refused for lacking a
declaration, and nothing declared has to be recorded.

A run answers the declarations of its own snapshot as `metric_definitions`, as it
does `step_inputs`. Where runs are compared, the newest run that declares a name
says what it means, so a unit added later also explains the older runs.

The server does not check a unit. `@loykin/unit` has the list of names; a unit it
does not have is written after the number. The difference of two percentages is
in percentage points.

A chart's `y` becomes a list. `bars`, `curve` and `scatter` have one metric;
`stacked` and `grouped` have several, a bar per run. Later kinds of data only add
to this: a source beside `y`, whose entries then name its columns. So the
stored charts change once.

Agents read and save the charts with `piper_get_experiment_charts` and
`piper_save_experiment_charts`, under the rules of the page: the member role, and
the revision the charts were made from.

## Tree nodes changed

- [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts):
  the new types, a service that the page and MCP share.
- [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle): `metric_definitions`.
- [ui](../architecture/components.md#ui): who says what is good, units, several metrics.
- [manifests](../playbooks/backend/manifests.md): `spec.metrics`.

## State: new or changed owners

None new. The declarations are in the run's snapshot, `charts_json` keeps its owner.

## Interfaces changed

contract-manifest (`spec.metrics`), contract-rest (`Run.metric_definitions`,
`ExperimentChart.y` and `type`), contract-mcp (both chart tools,
`metric_definitions` of `piper_list_runs` and `piper_get_run`), contract-db.

## Interactions with existing features

- Project scoping, deletion, retention, storage, runtimes: unchanged.
- Auth: a chart is read by a viewer and saved by a member, over MCP too.
- Remote Member: the Home's page expects charts in the new form, so a Member is
  upgraded with its Home.
- Editor: Design keeps `spec.metrics` as it keeps `spec.parameters`.

## Conflicts with principles and ADRs

None. The stored charts are moved by a migration, so no code reads the old form.

## Alternatives

- Units beside the values in `.metrics.json`: every run would repeat them, and
  `PIPER_METRIC` lines have no place for them.
- A definition per experiment, edited on the page: a second place that says what
  the pipeline measures, unknown to a run outside the experiment.
- A chart per kind with fields of its own: each later kind would change the saved form.

## Test plan

Unit tests of the declarations, the chart rules, the merge and the units; the
migration on SQLite and PostgreSQL with charts in the old form; MCP tools; the
experiment page in a browser.

## Rollout notes

A migration turns each stored `y` into a list. A client of the REST API that
saves charts has to send a list.
