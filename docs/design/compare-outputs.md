# The same file of every run side by side

> Status: Implemented

## Problem

A plot, a report in Markdown or a notebook's figure tells more than a metric, but to
compare it across six runs one had to open and close six previews.

## Non-goals

- Finding what differs between two pictures or texts.
- HTML reports: a page with scripts and a layout for a whole window has no room
  beside five others. The preview shows one at a time.

## Design

The experiment's page has a section Outputs: choose a file that the runs kept, and
it stands under each run's name, the baseline first. Anybody who sees the runs can
choose; the choice is in the page's URL. A picture opens large when pressed.

To keep a file on the page for everybody, it is a chart like the others: type
`output`, with `file` and nothing else. So there is one arrangement, one revision and
one permission, not a second list of chosen files.

Pictures, SVG, Markdown, CSV and notebooks can be chosen. A whole notebook is too long,
so its author tags the cells to compare with `compare`, and only their outputs
are shown. A CSV is the table of [table-charts](table-charts.md).

The lists of files are read with the page; a file only once it is chosen or a chart
names it, and not above the preview's limits. A run without the file, with one too
large or that may not be read says so, and the others are shown.

Files are somebody else's: SVG is an image, which runs nothing; Markdown and notebooks
use the renderer of the notebook preview, without raw HTML and outside pictures.

## Tree nodes changed

- [pipelines-experiment-charts](../architecture/components.md#pipelines-experiment-charts):
  the type `output`.
- [ui](../architecture/components.md#ui): the section and the chart; the file preview
  renders Markdown too.

## State: new or changed owners

None.

## Interfaces changed

contract-rest and contract-mcp: `ExperimentChart.type`.

## Interactions with existing features

- Auth, retention, Remote Member: the artifact routes as they are.
- An AI client can put such a file on the page but, over MCP, does not see pictures.

## Conflicts with principles and ADRs

None.

## Alternatives

- A saved list of outputs beside the charts: a second arrangement with its own
  conflicts and its own place on the page.
- Whole notebooks side by side: nobody finds the figure in six of them.

## Test plan

Unit tests of the chart rules and of the offered files; the section, a missing file
and scripts in an SVG in a browser.

## Rollout notes

None.
