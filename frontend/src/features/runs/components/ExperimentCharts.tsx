import { useCallback, useMemo, useState, type ReactNode, type Ref } from 'react'
import { BarChart, ChartTooltip, ScatterChart, TimeSeriesChart, type ChartDatumEvent, type ChartFormatters } from '@loykin/chartkit'
import { FormField, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { fmtDuration } from '@/lib/format'
import { axisUnit, fmtDifference } from '@/lib/unit'
import { barValues, curveLines, fieldDelta, firstRuns, fmtField, rankRuns, runInputs, scatterPoints, type ChartField, type Curve, type Goal } from '../chart'
import { parameterFields } from '../comparison'
import type { Run } from '../types'
import { useChartColors, useHover, useSeriesColor, type Hover } from '../useChart'

const fmtTick = ({ unit }: Pick<ChartField, 'unit'>, value: number) => fmtField({ unit: axisUnit(unit) }, value, 12)

/** Every digit of a tick: six make those between 0.9464101 and 0.9464105 all 0.94641. A bar's label has what people read. */
const fieldFormatters = (field: Pick<ChartField, 'unit'>): ChartFormatters => ({
  value: (value, { purpose }) => purpose === 'axis' ? fmtTick(field, value) : fmtField(field, value, purpose === 'label' ? 6 : 12),
})

export function ChoiceSelect<T extends string>({ id, label, items, value, placeholder, onChange }: {
  id: string
  label: string
  items: { value: T; label: string }[]
  /** None shows the placeholder. */
  value: T | null
  placeholder?: string
  onChange: (value: T) => void
}) {
  return (
    <FormField label={label} htmlFor={id} className="w-64">
      <Select items={items} value={value} onValueChange={next => next && onChange(next)}>
        <SelectTrigger id={id} size="sm"><SelectValue placeholder={placeholder} /></SelectTrigger>
        {/* As wide as its longest item: files and metrics of one step differ at the end of their names. */}
        <SelectContent align="start" className="w-max min-w-(--anchor-width) max-w-(--available-width)">
          {items.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
        </SelectContent>
      </Select>
    </FormField>
  )
}

export function FieldSelect({ fields, value, ...props }: {
  id: string
  label: string
  fields: ChartField[]
  value: ChartField
  onChange: (id: string) => void
}) {
  return <ChoiceSelect {...props} items={fields.map(field => ({ value: field.id, label: field.label }))} value={value.id} />
}

function RunTooltip({ hover, runs, labels, baselineId, values }: {
  hover: Hover<Run> | null
  runs: Run[]
  labels: Record<string, string>
  baselineId?: string
  values: (run: Run) => [name: string, value: ReactNode][]
}) {
  const varied = useMemo(() => parameterFields(runs, true), [runs])
  if (!hover) return null
  return (
    <ChartTooltip x={hover.x} y={hover.y} className="rounded-md border border-border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md">
      <p className="font-medium">{labels[hover.item.id]}{hover.item.id === baselineId && ' (baseline)'}</p>
      <dl className="mt-1 grid grid-cols-[auto_auto] gap-x-3">
        {[...values(hover.item), ...runInputs(hover.item, varied)].map(([name, value]) => (
          <div key={name} className="contents">
            <dt className="text-muted-foreground">{name}</dt>
            <dd className="text-right font-mono">{value}</dd>
          </div>
        ))}
      </dl>
    </ChartTooltip>
  )
}

/**
 * The box around a chart. It has the chart's height, so the page does not get
 * shorter while one is drawn anew. With `fill` it takes the height its parent
 * has left, and scrolls when the chart needs more.
 */
function ChartBox({ label, height, fill, boxRef, children }: {
  label: string
  /** What the chart needs. */
  height: number
  fill?: boolean
  boxRef?: Ref<HTMLDivElement>
  children: (height: number) => ReactNode
}) {
  const [room, setRoom] = useState(0)
  const measure = useCallback((outer: HTMLDivElement | null) => {
    if (!outer) return
    const observer = new ResizeObserver(([entry]) => setRoom(Math.floor(entry.contentRect.height)))
    observer.observe(outer)
    return () => observer.disconnect()
  }, [])
  const drawn = fill ? Math.max(height, room) : height
  return (
    <div ref={fill ? measure : undefined} className={fill ? 'chart-scroll min-h-0 flex-1 overflow-x-hidden overflow-y-auto' : undefined}>
      <div ref={boxRef} className="relative" style={{ minHeight: drawn }} role="img" aria-label={label}>{children(drawn)}</div>
    </div>
  )
}

const chartBody = (fill?: boolean) => fill ? 'flex h-full min-w-0 flex-col gap-2' : 'min-w-0 space-y-2'
const card = 'min-w-0 space-y-2 rounded-md border border-border p-4'
/** What a line or a point chart needs, on a page and in a box that may be low. */
const chartHeight = (fill?: boolean) => fill ? 100 : 280

const BARS = 10

/** The best runs of one metric, a bar each with the best on top; from zero, or from the baseline when it has the metric. */
export function MetricBars({ runs, labels, field, goal, baselineId, onOpenRun, fill }: {
  runs: Run[]
  labels: Record<string, string>
  field: ChartField
  goal: Goal
  baselineId?: string
  onOpenRun: (id: string) => void
  fill?: boolean
}) {
  const colors = useChartColors()
  const { hover, show, setBox } = useHover<Run>()
  const [all, setAll] = useState(false)
  const measured = useMemo(() => rankRuns(runs.filter(run => field.valueOf(run) !== undefined), field, goal), [runs, field, goal])
  const best: Run | undefined = measured[0]
  const bestValue = best && field.valueOf(best)
  // The chart puts its first category at the bottom.
  const { bars, categories, series, relative } = useMemo(() => {
    const bars = (all ? measured : firstRuns(measured, BARS, baselineId)).toReversed()
    const { relative, values } = barValues(bars, field, baselineId)
    return {
      bars, relative, categories: bars.map(run => labels[run.id]),
      series: [{ id: 'run', label: field.label, color: colors.run, values }],
    }
  }, [measured, all, labels, field, baselineId, colors])
  const formatters = useMemo((): ChartFormatters => relative
    ? { value: (value, { purpose }) => fmtDifference(value, purpose === 'axis' ? axisUnit(field.unit) : field.unit) }
    : fieldFormatters(field), [relative, field])
  const missing = runs.length - measured.length
  if (!best || bestValue === undefined) return <p className="text-sm text-muted-foreground">No run has a value for {field.label}.</p>

  return (
    <div className={chartBody(fill)}>
      <p className="text-sm text-muted-foreground">
        Best: <button type="button" className="font-medium text-foreground underline-offset-2 hover:underline" onClick={() => onOpenRun(best.id)}>{labels[best.id]}</button>
        {' '}with <span className="font-mono text-foreground">{fmtField(field, bestValue)}</span>.
        {relative && ` Bars show the difference from the baseline ${labels[baselineId!]}.`}
        {baselineId && !relative && ' The baseline has no value.'}
        {missing > 0 && ` ${missing} without a value.`}
      </p>
      <ChartBox label={`${field.label} by run`} height={Math.max(120, bars.length * 26 + 50)} fill={fill} boxRef={setBox}>{height => <>
        <BarChart
          orientation="horizontal"
          showValues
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
          const delta = from && run !== from ? fieldDelta(field, value, field.valueOf(from)) : undefined
          return [[field.label, value === undefined ? '—' : fmtField(field, value, 12)], ...(delta === undefined ? [] : [['Δ', delta] as [string, string]])]
        }} />
      </>}</ChartBox>
      {measured.length > BARS && (
        <Button size="sm" variant="ghost" className="self-start" aria-expanded={all} onClick={() => setAll(previous => !previous)}>
          {all ? `Show Best ${BARS}` : `Show All ${measured.length}`}
        </Button>
      )}
    </div>
  )
}

export function MetricCard({ onGoalChange, ...props }: Parameters<typeof MetricBars>[0] & { onGoalChange: (goal: Goal) => void }) {
  const { field, goal } = props
  return (
    <section aria-label={field.label} className={card}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="min-w-0 truncate text-sm font-medium" title={`${field.step}/${field.key}`}>{field.label}</h3>
        <Button size="sm" variant="outline" title="Change Which End Is Best"
          onClick={() => onGoalChange(goal === 'lowest' ? 'highest' : 'lowest')}>
          {goal === 'lowest' ? 'Lowest Is Best' : 'Highest Is Best'}
        </Button>
      </div>
      {field.description && <p className="text-xs text-muted-foreground">{field.description}</p>}
      <MetricBars {...props} />
    </section>
  )
}

/** Turns the series of a chart on and off. The chart's own legend cannot, or adds the values under the pointer, which moves the page. */
export function SeriesToggles({ series, hidden, onChange }: {
  series: { id: string; label: string; /** What else tells it from the others. */ note?: string; color: string; dash?: number[] }[]
  hidden: string[]
  onChange: (hidden: string[]) => void
}) {
  return (
    <div className="flex flex-wrap gap-x-4 gap-y-1">
      {series.map(({ id, label, note, color, dash }) => (
        <button key={id} type="button" aria-pressed={!hidden.includes(id)} aria-label={`Show ${label}`}
          title={note} className="inline-flex max-w-full min-w-0 items-center gap-1.5 text-xs aria-[pressed=false]:opacity-40"
          onClick={() => onChange(hidden.includes(id) ? hidden.filter(other => other !== id) : [...hidden, id])}>
          <span className={`w-4 shrink-0 border-t-2 ${dash ? 'border-dashed' : ''}`} style={{ borderColor: color }} />
          <span className="truncate">{label}</span>
          {note && <span className="max-w-64 truncate text-muted-foreground">{note}</span>}
        </button>
      ))}
    </div>
  )
}

/** Several metrics of each run in one bar, or in bars side by side. The runs stand as in the table: no single one is best. */
export function MetricGroups({ runs, labels, fields, colors, stacked, baselineId, onOpenRun, fill }: {
  runs: Run[]
  labels: Record<string, string>
  fields: ChartField[]
  /** Chosen for some of the fields, by id. */
  colors?: Record<string, string>
  stacked: boolean
  baselineId?: string
  onOpenRun: (id: string) => void
  fill?: boolean
}) {
  const colorOf = useSeriesColor(colors)
  const { hover, show, setBox } = useHover<Run>()
  const [all, setAll] = useState(false)
  const [hidden, setHidden] = useState<string[]>([])
  const measured = useMemo(() => runs.filter(run => fields.some(field => field.valueOf(run) !== undefined)), [runs, fields])
  // The chart puts its first category at the bottom.
  const bars = useMemo(() => (all ? measured : firstRuns(measured, BARS, baselineId)).toReversed(), [measured, all, baselineId])
  const series = useMemo(() => fields.map((field, i) => ({
    id: field.id, label: field.label, values: bars.map(run => field.valueOf(run) ?? null),
    // A metric keeps its color while others are hidden.
    color: colorOf(field.id, i),
  })), [fields, bars, colorOf])
  const shown = useMemo(() => series.filter(({ id }) => !hidden.includes(id)), [series, hidden])
  const formatters = useMemo((): ChartFormatters => {
    const shared = fields.every(field => field.unit === fields[0].unit) ? fields[0].unit : undefined
    return { value: (value, { purpose, seriesId }) => purpose === 'axis'
      ? fmtTick({ unit: shared }, value)
      : fmtField(fields.find(field => field.id === seriesId) ?? { unit: shared }, value, purpose === 'label' ? 6 : 12) }
  }, [fields])
  if (measured.length === 0) return <p className="text-sm text-muted-foreground">No run has a value for {fields.map(field => field.label).join(', ')}.</p>

  const missing = runs.length - measured.length
  const partly = measured.filter(run => fields.some(field => field.valueOf(run) === undefined)).length
  const rowHeight = stacked ? 26 : 12 + 14 * Math.max(1, shown.length)
  return (
    <div className={chartBody(fill)}>
      {(missing > 0 || partly > 0) && (
        <p className="text-sm text-muted-foreground">
          {[missing > 0 && `${missing} without a value.`, partly > 0 && `${partly} without some of the values, which are left out.`].filter(Boolean).join(' ')}
        </p>
      )}
      <ChartBox label={`${fields.map(field => field.label).join(', ')} by run`} height={Math.max(120, bars.length * rowHeight + 50)} fill={fill} boxRef={setBox}>{height => <>
        <BarChart
          orientation="horizontal"
          showValues
          stacked={stacked}
          categories={bars.map(run => labels[run.id])}
          series={shown}
          formatters={formatters}
          height={height}
          renderEmpty={() => <span className="text-sm text-muted-foreground">Every metric is hidden.</span>}
          onDatumClick={event => onOpenRun(bars[event.datumIndex].id)}
          onDatumHover={event => show(event ? bars[event.datumIndex] : undefined, event)}
        />
        <RunTooltip hover={hover} runs={runs} labels={labels} baselineId={baselineId} values={run => {
          const from = runs.find(item => item.id === baselineId)
          return fields.map(field => {
            const value = field.valueOf(run)
            const delta = from && run !== from ? fieldDelta(field, value, field.valueOf(from)) : undefined
            return [field.label, `${value === undefined ? '—' : fmtField(field, value, 12)}${delta === undefined ? '' : ` (Δ ${delta})`}`]
          })
        }} />
      </>}</ChartBox>
      <SeriesToggles series={series} hidden={hidden} onChange={setHidden} />
      {measured.length > BARS && (
        <Button size="sm" variant="ghost" className="self-start" aria-expanded={all} onClick={() => setAll(previous => !previous)}>
          {all ? `Show First ${BARS}` : `Show All ${measured.length}`}
        </Button>
      )}
    </div>
  )
}

/** One line per run over the records of one metric, such as one per epoch. */
export function CurveLines({ curve, axis, runs, labels, onOpenRun, fill }: {
  curve: Curve
  /** The horizontal axis. */
  axis: 'record' | 'time'
  runs: Run[]
  labels: Record<string, string>
  onOpenRun: (id: string) => void
  fill?: boolean
}) {
  const colors = useChartColors()
  const [hidden, setHidden] = useState<string[]>([])
  const { data, series, legend } = useMemo(() => {
    const drawn = runs.map((run, i) => ({ run, i })).filter(({ run }) => curve.points[run.id])
    const { xs, lines } = curveLines(curve, drawn.map(({ run }) => run.id), axis)
    const varied = parameterFields(runs, true)
    const series = drawn.map(({ run, i }) => ({
      id: run.id, label: labels[run.id], ...colors.line(i), width: 2, pointShow: xs.length <= 30, spanGaps: axis === 'time',
    }))
    return {
      data: [xs, ...lines] as Parameters<typeof TimeSeriesChart>[0]['data'],
      series,
      // The end of an ID says nothing to people; what the run was given does.
      legend: series.map((item, at) => ({ ...item, note: drawn[at].run.name ? undefined : runInputs(drawn[at].run, varied).map(([name, value]) => `${name}=${value}`).join(', ') })),
    }
  }, [curve, axis, runs, labels, colors])
  const formatters = useMemo(() => ({ ...fieldFormatters(curve), time: axisTime[axis] }), [curve, axis])

  return (
    <div className={chartBody(fill)}>
      {data[0].length < 2 && <p className="text-sm text-muted-foreground">The values were recorded at the same moment. Record order shows them apart.</p>}
      <ChartBox label={`${curve.label} by ${axis}`} height={chartHeight(fill)} fill={fill}>{height => (
        <TimeSeriesChart
          // The chart keeps the range it shows when its data changes, which on another axis is no range of the data.
          key={`${axis} ${curve.id}`}
          data={data}
          series={series}
          formatters={formatters}
          xShowDate={false}
          legendPosition="none"
          hiddenSeriesIds={hidden}
          onHiddenSeriesIdsChange={setHidden}
          height={height}
          onDatumClick={event => onOpenRun(event.seriesId)}
        />
      )}</ChartBox>
      <SeriesToggles series={legend} hidden={hidden} onChange={setHidden} />
    </div>
  )
}

export function CurveCard(props: Omit<Parameters<typeof CurveLines>[0], 'axis'>) {
  const { curve } = props
  return (
    <section aria-label={`${curve.label} curve`} className={card}>
      <h3 className="truncate text-sm font-medium" title={curve.label}>{curve.label}</h3>
      <CurveLines {...props} axis="record" />
    </section>
  )
}

/** The chart's horizontal axis is made for the time of day; here it counts records or seconds. */
const axisTime = {
  record: (record: number) => Number.isInteger(record) ? String(record) : '',
  time: (seconds: number) => fmtDuration(new Date(0).toISOString(), new Date(seconds * 1000).toISOString()),
}

/** One point per run that has both values. */
export function RunScatter({ runs, labels, x, y, baselineId, onOpenRun, fill }: {
  runs: Run[]
  labels: Record<string, string>
  x: ChartField
  y: ChartField
  baselineId?: string
  onOpenRun: (id: string) => void
  fill?: boolean
}) {
  const colors = useChartColors()
  const { hover, show, setBox } = useHover<Run>()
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
  const formatters = useMemo((): ChartFormatters => ({
    value: (value, { axis }) => fmtTick(axis === 'x' ? x : y, value),
  }), [x, y])
  const runAt = (event: ChartDatumEvent) => groups[event.seriesId as keyof typeof groups][event.datumIndex].run

  return (
    <div className={chartBody(fill)}>
      <p className="flex flex-wrap items-center gap-x-1.5 text-sm text-muted-foreground">
        <span>{y.label} (vertical) by {x.label} (horizontal).</span>
        {missing > 0 && <span>{missing} without both values.</span>}
        {groups.baseline.length > 0 && <span className="inline-flex items-center gap-1.5"><span className="size-2 rounded-full bg-[var(--chart-2)]" />Baseline {labels[baselineId!]}</span>}
      </p>
      <ChartBox label={`${y.label} by ${x.label}`} height={chartHeight(fill)} fill={fill} boxRef={setBox}>{height => <>
        <ScatterChart
          series={series}
          formatters={formatters}
          height={height}
          renderEmpty={() => <span className="text-sm text-muted-foreground">No run has both values.</span>}
          onDatumClick={event => onOpenRun(runAt(event).id)}
          onDatumHover={event => show(event ? runAt(event) : undefined, event)}
        />
        <RunTooltip hover={hover} runs={runs} labels={labels} baselineId={baselineId} values={run => [y, x]
          .filter(field => field.id.startsWith('metric:'))
          .filter((field, i, all) => all.indexOf(field) === i)
          .map(field => {
            const value = field.valueOf(run)
            return [field.label, value === undefined ? '—' : fmtField(field, value, 12)]
          })} />
      </>}</ChartBox>
    </div>
  )
}
