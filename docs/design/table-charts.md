# Charts of a table each run kept

> Status: Implemented

## Problem

A metric is one number. Defects by kind, a series over days or how the errors
spread need a table, and the page could not draw one: people printed twenty
metrics, or downloaded a file per run.

## Non-goals

- Piper adds nothing up. A histogram counts the rows of one column; everything else is
  drawn as the step wrote it, and two rows for one place are said, not summed.
- Box plots, heatmaps, Parquet or JSON tables.
- Pictures and other files beside each other: [compare-outputs](compare-outputs.md).

## Design

What is drawn and how are apart. A chart names a `file`, `step/artifact/path` of a
CSV or TSV, which every run of the experiment may have under the same name. Then
`y`, `x` and `series` are `column:<name>`. Without `file` a chart draws metrics as
before. New types: `line`, `histogram` and `table` of a file, `pie` of a file or of
several metrics; `stacked` and `grouped` draw either.

The server reads the file (`GET /runs/{id}/tables/{path}`) and says what each column
is: a number, a time or text. One reader decides that, for the page and for an AI
client. A column is what all its cells are, so an id with leading zeros or
more digits than a number keeps stays text. At most 5 MiB, 50000 rows and 100
columns: a larger table is refused with the limit, because a chart of its first
rows would say something else.

The page draws up to six runs side by side with the baseline first, over the same
categories, colors, axis range and bins; one line per run goes into one chart, for
ten. The runs a chart takes are the first of the table, as with the learning curves.
A run without the file, without the column, or with a table that is too large says
so in its place, and the others are drawn. Times are shown as the file has them, with
its zone named.

A file is read when a chart that names it is drawn. The dialog asks for the data
first and offers the types which the columns can draw.

## Tree nodes changed

- [pipelines-lifecycle](../architecture/components.md#pipelines-lifecycle): reads a
  kept file as a table.
- [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts):
  the new types, `file` and `series`.
- [ui](../architecture/components.md#ui): draws them.

## State: new or changed owners

None. The file stays an artifact of its run.

## Interfaces changed

contract-rest (the route, `ExperimentChart.file`, `series` and `type`), contract-mcp
(`piper_read_run_table`, the chart tools).

## Interactions with existing features

- Project scoping and auth: as for artifacts, a viewer of the run's project.
- `artifact_contents` of a project also covers the MCP tool: a table is contents.
- Deletion and retention: a deleted run takes its file along; the chart names the
  file, so it draws the runs that are left.
- Remote Member: the route is relayed like the other run routes. A Member before this
  version answers 404 for it.
- Retry: a table is read again when its run is over.

## Conflicts with principles and ADRs

None. The stored charts need no migration: both new fields are optional.

## Alternatives

- Reading the CSV in the page: AI clients would need a second reader with its own
  idea of what a number is.
- Filters and sums in the chart, as dashboards have: a second place that says what a
  result means, next to the pipeline's code, and for one file a query language.
- A format of Piper's own for tables: every library writes CSV.

## Test plan

Unit tests of the reader, of the chart rules and of what the page draws from tables;
the route and the MCP tool, with another project's run; the guide's example on bare
metal; the page and the dialog in a browser.

## Rollout notes

None.
