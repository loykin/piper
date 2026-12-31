# Say what a metric means

> File: [`metrics.yaml`](../../examples/guide/metrics.yaml)

A step records a metric as a name and a number. `spec.metrics` says what the
number is:

```yaml
  metrics:
    - name: found
      label: Found
      description: Share of the defects that were found.
      unit: percent
      goal: highest
    - name: missed
      label: Missed
      unit: percent
      goal: lowest
    - name: checked
      label: Parts Checked
      unit: parts
```

| Field | Meaning |
|---|---|
| `name` | The metric in every step, or `step/name` for one step, which goes before the other |
| `label` | What the pages call it |
| `description` | Shown with the chart and the column of the metric |
| `unit` | Written with the number |
| `goal` | `lowest` or `highest`: which end is best. Without it, the page guesses from the name |

Only `name` is required. The order of the list is the order of the columns and the
charts; metrics that are not in it follow.

- `percent` is for 0 to 100 and `percentunit` for 0 to 1; both are shown as a
  percentage. `bytes`, `ms`, `s` and `usd` are some more that Piper formats. Any
  other text, such as `dB`, is written after the number.
- The difference of two percentages is in percentage points, `%p`.
- Declaring a metric records nothing, and a metric that is not declared is
  recorded and shown as before.
- Runs keep the declarations they started with. Where runs are compared, those of
  the newest run count, so a unit added today also explains the runs of yesterday.

## Several metrics in one chart

On the experiment's page, press **Edit Charts**, then **Add Chart**, and choose the
type **Stacked Bars** for parts of a whole, such as `Found` and `Missed`, or
**Grouped Bars** to put metrics side by side. **Add Metric** adds one more; the
arrow moves it up. Each run is one bar, or one group of bars.

For more than one number per run, see [tables](tables.md).

An AI client reads the declarations with the runs, and can arrange these charts too.

In the editor, write the declarations in the YAML tab. Design keeps them.
