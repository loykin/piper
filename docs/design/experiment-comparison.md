# Experiment comparison and sweep authoring

> Status: Implemented

## Rationale

The same blank rate can mean 0.1 in train and 0.2 in evaluate. The run's
stored definition preserves both defaults even if someone edits the
template later. Sorting can also move the baseline to a different row.
Charts have a page of their own because a panel is too narrow for more than
six runs beside their table; the panel stays for a quick look and links to it.
Every metric and parameter is drawn at once: choosing them one at a time hid what
to compare. Curves count records rather than epochs, because a step prints values
without a number; a retried step's records follow those of the attempt before.
Parallel coordinates need a chart chartkit does not have. Parameter importance was
left out: with few runs it misleads.

People arrange charts because each experiment asks another question, and share
the result because they compare the runs together. The axes are chosen from the
recorded metrics and parameters; a query language, as dashboards for monitoring
have, would be more to learn than there is to choose. The arrangement is saved for
the project, not per person. The default is computed rather than saved, so it also
shows a metric the next run adds. A save that would overwrite another person's asks
first instead of merging: two layouts have no sensible union.
What a metric means and charts of several metrics:
[metric-meaning](metric-meaning.md).
See [run inputs](../playbooks/backend/pipelines.md#stored-pipelines-and-templates),
[comparison](../architecture/components.md#ui) and
[Sweep editing](../playbooks/frontend/forms.md) for the implemented rules.

A run's name is optional and need not be unique, as in other experiment
trackers: people name runs by what they changed and repeat that. A rerun is the
same thing again, so it keeps the name and is told apart by its ID and start
time. Refused: a "Clone of" prefix, and numbering equal names.

Value lists fill the table instead of being a second kind of sweep, so what is
sent stays a list of runs that can be read and shortened before it starts.
Only the full product is offered: varying one key at a time is a few edits in
the table. The bound of 100 runs is the server's, so it also holds for
direct API requests.
