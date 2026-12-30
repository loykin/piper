import { useMemo, useState, type ReactNode } from 'react'
import { BarChart, ChartTooltip, ScatterChart, TimeSeriesChart, type ChartDatumEvent } from '@loykin/chartkit'
import { FormField, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { useIsDarkTheme } from '@/shared/hooks/useIsDarkTheme'
import { Button } from '@/components/ui/button'
import { barValues, firstRuns, rankRuns, runInputs, scatterPoints, type ChartField, type Curve, type Goal } from '../chart'
import { metricDelta, parameterFields } from '../comparison'
import type { Run } from '../types'

/** A canvas cannot read a CSS variable, so the theme's color is resolved, again when the theme changes. */
function useChartColors() {
  const dark = useIsDarkTheme()
  return useMemo(() => {
    void dark
    const style = getComputedStyle(document.documentElement)
    const lines = [1, 2, 3, 4, 5].map(n => style.getPropertyValue(`--chart-${n}`).trim())
    return { run: lines[0], baseline: lines[1], best: lines[2], lines }
  }, [dark])
}

/** Every digit of a tick: the chart's own three make the ticks between 0.94641 and 0.94645 all 0.946. */
const formatters = { value: (value: number) => value.toLocaleString(undefined, { maximumSignificantDigits: 12 }) }

export function FieldSelect({ id, label, fields, value, onChange }: {
  id: string
  label: string
  fields: ChartField[]
  value: ChartField
  onChange: (id: string) => void
}) {
  const items = fields.map(field => ({ value: field.id, label: field.label }))
  return (
    <FormField label={label} htmlFor={id} className="w-64">
      <Select items={items} value={value.id} onValueChange={next => next && onChange(next)}>
        <SelectTrigger id={id} size="sm"><SelectValue /></SelectTrigger>
        <SelectContent>
          {items.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
        </SelectContent>
      </Select>
    </FormField>
  )
}

interface Hover { run: Run; x: number; y: number }

function RunTooltip({ hover, runs, labels, baselineId, values }: {
  hover: Hover | null
  runs: Run[]
  labels: Record<string, string>
  baselineId?: string
  values: (run: Run) => [name: string, value: ReactNode][]
}) {
  const varied = useMemo(() => parameterFields(runs, true), [runs])
  if (!hover) return null
  return (
    <ChartTooltip x={hover.x} y={hover.y} className="rounded-md border border-border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md">
      <p className="font-medium">{labels[hover.run.id]}{hover.run.id === baselineId && ' (baseline)'}</p>
      <dl className="mt-1 grid grid-cols-[auto_auto] gap-x-3">
        {[...values(hover.run), ...runInputs(hover.run, varied)].map(([name, value]) => (
          <div key={name} className="contents">
            <dt className="text-muted-foreground">{name}</dt>
            <dd className="text-right font-mono">{value}</dd>
          </div>
        ))}
      </dl>
    </ChartTooltip>
  )
}

/** ChartTooltip is placed from the corner of the box around the chart. */
function useRunHover() {
  const [hover, setHover] = useState<Hover | null>(null)
  const [box, setBox] = useState<HTMLDivElement | null>(null)
  function show(run: Run | undefined, event: ChartDatumEvent<unknown> | null) {
    if (!run || !event || !box) return setHover(null)
    const { left, top } = box.getBoundingClientRect()
    setHover({ run, x: event.clientX - left, y: event.clientY - top })
  }
  return { hover, show, setBox }
}

const BARS = 10

/** The best runs of one metric, a bar each with the best on top; from zero, or from the baseline when it has the metric. */
export function MetricCard({ runs, labels, field, goal, onGoalChange, baselineId, onOpenRun }: {
  runs: Run[]
  labels: Record<string, string>
  field: ChartField
  goal: Goal
  onGoalChange: (goal: Goal) => void
  baselineId?: string
  onOpenRun: (id: string) => void
}) {
  const colors = useChartColors()
  const { hover, show, setBox } = useRunHover()
  const [all, setAll] = useState(false)
  const measured = useMemo(() => rankRuns(runs.filter(run => field.valueOf(run) !== undefined), field, goal), [runs, field, goal])
  const best = measured[0]
  // The chart puts its first category at the bottom.
  const { bars, categories, series, relative } = useMemo(() => {
    const bars = (all ? measured : firstRuns(measured, BARS, baselineId)).toReversed()
    const { relative, values } = barValues(bars, field, baselineId)
    const bestAt = bars.length - 1
    return {
      bars, relative, categories: bars.map(run => labels[run.id]),
      series: [
        { id: 'run', label: field.label, color: colors.run, values: values.map((value, i) => i === bestAt ? null : value) },
        { id: 'best', label: field.label, color: colors.best, values: values.map((value, i) => i === bestAt ? value : null) },
      ],
    }
  }, [measured, all, labels, field, baselineId, colors])
  const missing = runs.length - measured.length
  const height = Math.max(120, bars.length * 26 + 50)

  return (
    <section aria-label={field.label} className="min-w-0 space-y-2 rounded-md border border-border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="min-w-0 truncate text-sm font-medium" title={field.label}>{field.label}</h3>
        <Button size="sm" variant="outline" title="Change Which End Is Best"
          onClick={() => onGoalChange(goal === 'lowest' ? 'highest' : 'lowest')}>
          {goal === 'lowest' ? 'Lowest Is Best' : 'Highest Is Best'}
        </Button>
      </div>
      <p className="text-sm text-muted-foreground">
        <span className="mr-1.5 inline-block size-2 rounded-full bg-[var(--chart-3)]" />
        Best: <button type="button" className="font-medium text-foreground underline-offset-2 hover:underline" onClick={() => onOpenRun(best.id)}>{labels[best.id]}</button>
        {' '}with <span className="font-mono text-foreground">{field.valueOf(best)}</span>.
        {relative && ` Bars show the difference from the baseline ${labels[baselineId!]}.`}
        {baselineId && !relative && ' The baseline has no value.'}
        {missing > 0 && ` ${missing} without a value.`}
      </p>
      <div ref={setBox} className="relative" style={{ minHeight: height }} role="img" aria-label={`${field.label} by run`}>
        <BarChart
          orientation="horizontal"
          stacked
          categories={categories}
          series={series}
          formatters={formatters}
          height={height}
          onDatumClick={event => onOpenRun(bars[event.datumIndex].id)}
          onDatumHover={event => show(event ? bars[event.datumIndex] : undefined, event)}
        />
        <RunTooltip hover={hover} runs={runs} labels={labels} baselineId={baselineId} values={run => {
          const value = field.valueOf(run)
          const from = runs.find(item => item.id === baselineId)
          const delta = from && run !== from ? metricDelta(value, field.valueOf(from)) : undefined
          return [[field.label, value ?? '—'], ...(delta === undefined ? [] : [['Δ', delta] as [string, string]])]
        }} />
      </div>
      {measured.length > BARS && (
        <Button size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll(previous => !previous)}>
          {all ? `Show Best ${BARS}` : `Show All ${measured.length}`}
        </Button>
      )}
    </section>
  )
}

const CURVE_HEIGHT = 280

/** One line per run over the records of one metric, such as one per epoch. */
export function CurveCard({ curve, runs, labels, onOpenRun }: {
  curve: Curve
  runs: Run[]
  labels: Record<string, string>
  onOpenRun: (id: string) => void
}) {
  const colors = useChartColors()
  const [hidden, setHidden] = useState<string[]>([])
  const { data, series } = useMemo(() => {
    const drawn = runs.map((run, i) => ({ run, i })).filter(({ run }) => curve.values[run.id])
    const length = Math.max(...drawn.map(({ run }) => curve.values[run.id].length))
    const records = Array.from({ length }, (_, i) => i + 1)
    return {
      data: [records, ...drawn.map(({ run }) => records.map((_, i) => curve.values[run.id][i] ?? null))] as Parameters<typeof TimeSeriesChart>[0]['data'],
      // A run has the same line in every chart; five colors, then the same ones dashed.
      series: drawn.map(({ run, i }) => ({
        id: run.id, label: labels[run.id], color: colors.lines[i % colors.lines.length],
        width: 2, pointShow: length <= 30, ...(i >= colors.lines.length ? { dash: [6, 4] } : {}),
      })),
    }
  }, [curve, runs, labels, colors])

  return (
    <section aria-label={`${curve.label} curve`} className="min-w-0 space-y-2 rounded-md border border-border p-4">
      <h3 className="truncate text-sm font-medium" title={curve.label}>{curve.label}</h3>
      <div className="relative" style={{ minHeight: CURVE_HEIGHT }} role="img" aria-label={`${curve.label} by record`}>
        <TimeSeriesChart
          data={data}
          series={series}
          formatters={curveFormatters}
          xShowDate={false}
          legendPosition="none"
          hiddenSeriesIds={hidden}
          onHiddenSeriesIdsChange={setHidden}
          height={CURVE_HEIGHT}
          onDatumClick={event => onOpenRun(event.seriesId)}
        />
      </div>
      {/* The chart's own legend adds the values under the pointer, which moves the page when they need another line. */}
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        {series.map(({ id, label, color, dash }) => (
          <button key={id} type="button" aria-pressed={!hidden.includes(id)} aria-label={`Show ${label}`}
            className="inline-flex items-center gap-1.5 text-xs aria-[pressed=false]:opacity-40"
            onClick={() => setHidden(previous => previous.includes(id) ? previous.filter(other => other !== id) : [...previous, id])}>
            <span className={`w-4 border-t-2 ${dash ? 'border-dashed' : ''}`} style={{ borderColor: color }} />
            {label}
          </button>
        ))}
      </div>
    </section>
  )
}

/** The chart's horizontal axis is made for seconds; here it counts records. */
const curveFormatters = { ...formatters, time: (record: number) => Number.isInteger(record) ? String(record) : '' }

/** The box around a chart has the chart's height, so the page does not get shorter while one is drawn anew. */
const SCATTER_HEIGHT = 280

/** One point per run that has both values. */
export function RunScatter({ runs, labels, x, y, baselineId, onOpenRun }: {
  runs: Run[]
  labels: Record<string, string>
  x: ChartField
  y: ChartField
  baselineId?: string
  onOpenRun: (id: string) => void
}) {
  const colors = useChartColors()
  const { hover, show, setBox } = useRunHover()
  const { groups, series, missing } = useMemo(() => {
    const points = scatterPoints(runs, x, y)
    const groups = {
      run: points.filter(point => point.run.id !== baselineId),
      baseline: points.filter(point => point.run.id === baselineId),
    }
    const series = (['run', 'baseline'] as const).map(id => ({
      id, label: id, color: colors[id], pointSize: 10, xs: groups[id].map(point => point.x), ys: groups[id].map(point => point.y),
    }))
    return { groups, series, missing: runs.length - points.length }
  }, [runs, x, y, baselineId, colors])
  const runAt = (event: ChartDatumEvent) => groups[event.seriesId as keyof typeof groups][event.datumIndex].run

  return (
    <>
      <p className="flex flex-wrap items-center gap-x-1.5 text-sm text-muted-foreground">
        <span>{y.label} (vertical) by {x.label} (horizontal).</span>
        {missing > 0 && <span>{missing} without both values.</span>}
        {groups.baseline.length > 0 && <span className="inline-flex items-center gap-1.5"><span className="size-2 rounded-full bg-[var(--chart-2)]" />Baseline {labels[baselineId!]}</span>}
      </p>
      <div ref={setBox} className="relative" style={{ minHeight: SCATTER_HEIGHT }} role="img" aria-label={`${y.label} by ${x.label}`}>
        <ScatterChart
          series={series}
          formatters={formatters}
          height={SCATTER_HEIGHT}
          renderEmpty={() => <span className="text-sm text-muted-foreground">No run has both values.</span>}
          onDatumClick={event => onOpenRun(runAt(event).id)}
          onDatumHover={event => show(event ? runAt(event) : undefined, event)}
        />
        <RunTooltip hover={hover} runs={runs} labels={labels} baselineId={baselineId} values={run => [y, x]
          .filter(field => field.id.startsWith('metric:'))
          .filter((field, i, all) => all.indexOf(field) === i)
          .map(field => [field.label, field.valueOf(run) ?? '—'])} />
      </div>
    </>
  )
}
