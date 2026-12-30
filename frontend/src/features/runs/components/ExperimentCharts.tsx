import { useMemo, useState, type ReactNode } from 'react'
import { BarChart, ChartTooltip, ScatterChart, type ChartDatumEvent } from '@loykin/chartkit'
import { FormField, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { useIsDarkTheme } from '@/shared/hooks/useIsDarkTheme'
import { barValues, runInputs, scatterPoints, type ChartField } from '../chart'
import { metricDelta, parameterFields } from '../comparison'
import type { Run } from '../types'

/** A canvas cannot read a CSS variable, so the theme's color is resolved, again when the theme changes. */
function useChartColors() {
  const dark = useIsDarkTheme()
  return useMemo(() => {
    void dark
    const style = getComputedStyle(document.documentElement)
    return { run: style.getPropertyValue('--chart-1').trim(), baseline: style.getPropertyValue('--chart-2').trim() }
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
  // A parameter and a metric can have the same name.
  const items = fields.map(field => ({ value: field.id, label: `${field.label}${field.id.startsWith('param:') ? ' (parameter)' : ''}` }))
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

/** One bar per run, the first on top; from zero, or from the baseline when it has the metric. */
export function MetricBars({ runs, labels, field, baselineId, onOpenRun }: {
  runs: Run[]
  labels: Record<string, string>
  field: ChartField
  baselineId?: string
  onOpenRun: (id: string) => void
}) {
  const colors = useChartColors()
  const { hover, show, setBox } = useRunHover()
  // The chart puts its first category at the bottom.
  const { bars, categories, series, relative } = useMemo(() => {
    const bars = runs.toReversed()
    const { relative, values } = barValues(bars, field, baselineId)
    return { bars, relative, categories: bars.map(run => labels[run.id]), series: [{ id: field.id, label: field.label, color: colors.run, values }] }
  }, [runs, labels, field, baselineId, colors])
  const missing = series[0].values.filter(value => value === null).length
  const height = Math.max(160, bars.length * 28 + 50)

  return (
    <>
      <p className="text-sm text-muted-foreground">
        {relative ? `Difference in ${field.label} from the baseline ${labels[baselineId!]}.` : `${field.label} of each run.`}
        {baselineId && !relative && ' The baseline has no value for this metric.'}
        {missing > 0 && ` ${missing} without a value.`}
      </p>
      <div ref={setBox} className="relative" style={{ minHeight: height }} role="img" aria-label={`${field.label} by run`}>
        <BarChart
          orientation="horizontal"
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
    </>
  )
}

/** The box around a chart has the chart's height, so the page does not get shorter while one is drawn anew. */
const SCATTER_HEIGHT = 320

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
