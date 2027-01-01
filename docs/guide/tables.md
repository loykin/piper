# Draw a table of every run

> File: [`tables.yaml`](../../examples/guide/tables.yaml)

A metric is one number per run. When a result has many, such as a count for each kind
of defect or for each day, write it as a CSV file into an output of the step:

```yaml
      outputs:
        - name: report
          path: report
```

```python
write("by_kind.csv", ["kind", "result", "count"], [
    ["scratch", "found", 81],
    ["scratch", "missed", 43],
    # …
])
```

Run the pipeline several times under one experiment. On the experiment's page, press
**Edit Charts**, then **Add Chart**. Under **Data**, choose the file. Every run has it
under the same name, so one chart draws all of them.

| Type | Draws |
|---|---|
| Stacked Bars, Grouped Bars | A bar for each value of **Category**; **Split By** or several columns divide it |
| Line | Columns over a time or a number; one line per run, or a chart per run when there are several |
| Histogram | How many rows have a value in each range of one column |
| Pie | One column as parts of a whole; every row needs a value. Stacked bars show differences between runs better |
| Table | The rows, with the difference from the baseline where the texts of a row match |

Only the types which the columns can draw are offered.

- Piper adds nothing up. Two rows for the same category are refused with a message:
  count or average them in the step.
- The first line has the column names. A column is a number or a time when every
  filled cell is one. `007` stays text. Times are shown as they are written.
- A file has at most 5 MiB, 50,000 rows and 100 columns. A larger one is not cut
  off; the page says so.
- Runs side by side have the same axes and colors: the first six of the table, the
  baseline first. Sort the table to draw others.
- **Colors** under **Edit Chart** gives a value of its own color, such as green for
  `ok`. It belongs to the chart, so everybody sees it.
- A run that lacks the file or a column says so in its place.

## Pictures and texts side by side

**Outputs**, below the charts, puts any file the runs kept next to each other: a
picture, an SVG, a Markdown file, a CSV or a notebook. Press a picture to enlarge it.
The address of the page keeps the choice, so a link shows the same. To leave the file on
the page for everybody, add it as a chart: the same files are under **Data**.

Of a notebook only the outputs of cells with the tag `compare` are shown. In JupyterLab
select the cell, open **Property Inspector** (the gears at the upper right) and add
the tag under **Cell Tags**.

An AI client reads such a CSV file by columns and rows with `piper_read_run_table`, and
can arrange these charts too.
