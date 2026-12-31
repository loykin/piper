# The page of an experiment is one document

> Status: Implemented

## Problem

An experiment is only a name on runs, so there was no place to write why it was run or
what came out. Its arranged charts stayed with that one name: the next experiment of the
same pipeline started from the default ones, and nothing could be taken to another
project or installation.

## Non-goals

- An experiment as a resource with an id, a rename or a delete.
- Taking runs, metric values or files along.
- Reading data from an address outside Piper.
- Any change to pipelines, templates or services.

## Design

What people put on an experiment's page is one JSON document, as a Grafana dashboard is:
a description and the charts. It is stored, answered by the API and exported in the same
form, so a new part of the page is a new field and needs no migration. The server still
checks every field.

The description is plain text, shown on the page and in the list's panel but not in the
list. Without `charts` the page shows its default ones; an empty list means that all were
removed. Going back to the default is saving the page without charts, so the description
stays.

Export writes the document with the charts the page shows, arranged or default. Import
opens a file in the chart editor; nothing is stored before it is saved there. The file's
description replaces the present one, unless it has none.

The page is coupled to runs by name only: `step/metric`, `step/parameter`,
`step/artifact/file`. Neither saving nor importing asks whether they exist. A chart whose
metric or file a run lacks says so in its place, and everything else is shown.

## Tree nodes changed

- [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts):
  owns the document, no longer only the charts.
- [ui](../architecture/components.md#ui): description, export and import.
- [store](../architecture/components.md#store): `charts_json` becomes `page_json`.

## State: new or changed owners

The description, with `pipelines-experiment-charts`. The table and the route keep their
names.

## Interfaces changed

- contract-rest: `description` in `ExperimentCharts` and `SaveExperimentChartsRequest`,
  `charts` optional in both; `DELETE /experiment-charts/{experiment}` is gone, since a save
  without charts does the same and checks the revision.
- contract-mcp: `piper_get_experiment_charts` answers the description, and
  `piper_save_experiment_charts` takes it; what a call leaves out stays.
- The exported file: `version` (1), `experiment`, `description`, `charts`.

## Interactions with existing features

- Auth: the viewer role reads and exports, the member role writes and imports.
- Retention: the page outlives its runs, as the charts did.
- Remote Member: the page is in the Member's execution store.

## Conflicts with principles and ADRs

None.

## Alternatives

- A row per experiment with columns for each part: a second owner of the name beside the
  runs, and a migration per part.
- A chart type for notes: a reset of the charts would take the description away.
- The description in the pipeline: an experiment can have runs of several pipelines.

## Test plan

The migration on SQLite and PostgreSQL; the rules of the service; a description, export,
and import with missing names in a browser.

## Rollout notes

The migration wraps the stored charts. API clients that reset the charts save the page
without them.
