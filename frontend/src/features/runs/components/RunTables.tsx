import { useMemo, useState, type ReactNode } from 'react'
import { BarChart, ChartTooltip, PieChart, TimeSeriesChart, type ChartFormatters } from '@loykin/chartkit'
import { errorMessage, fmtMetric } from '@/lib/format'
import { fmtDifference } from '@/lib/unit'
import { firstRuns, fmtField, sideBySide, type ChartField } from '../chart'
import type { ChartSpec } from '../chartBoard'
import { useRunTables } from '../hooks'
import {
  matchRows, pieProblem, sliceSeries, tableBars, tableCells, tableHistogram, tableLines, tablePies,
  type RunFile, type RunPart, type Slice, type TableSpec,
} from '../tables'
import { filesDeletedText } from '../retention'
import type { Run, RunTable } from '../types'
import { useChartColors, useHover, useSeriesColor } from '../useChart'
import { SeriesToggles } from './ExperimentCharts'

/** Lines of runs in one chart. */
const LINES = 10
const TABLE_ROWS = 200

const number = (value: number) => fmtMetric(value)
const formatters: ChartFormatters = { value: value => number(value) }
const share = (value: number) => `${(value * 100).toLocaleString(undefined, { maximumSignificantDigits: 3 })}%`

export interface RunNames {
  labels: Record<string, string>
  baselineId?: string
  onOpenRun: (id: string) => void
}

/** One part per run next to each other, each under the run's name. A run without one says why. */
export function RunParts<T>({ runs, parts, names, height, width = 168, children }: {
  runs: Run[]
  parts: RunPart<T>[]
  names: RunNames
  /** The least a part needs; they share what the box has more. */
  height: number
  /** The least it needs across, in pixels. */
  width?: number
  children: (value: T, run: Run) => ReactNode
}) {
  const { labels, baselineId, onOpenRun } = names
  const byRun = new Map(parts.map(part => [part.run, part]))
  return (
    <div className="chart-scroll min-h-0 flex-1 overflow-x-hidden overflow-y-auto">
      <ul className="grid min-h-full gap-x-4 gap-y-3"
        style={{ gridTemplateColumns: `repeat(auto-fit, minmax(min(100%, ${width}px), 1fr))`, gridAutoRows: `minmax(${height + 24}px, 1fr)` }}>
        {runs.map(run => {
          const part = byRun.get(run.id)
          return (
            <li key={run.id} aria-label={labels[run.id]} className="flex min-w-0 flex-col gap-1">
              <p className="flex min-w-0 items-baseline gap-1.5 text-sm">
                <button type="button" title={labels[run.id]} className="min-w-0 truncate font-medium underline-offset-2 hover:underline" onClick={() => onOpenRun(run.id)}>{labels[run.id]}</button>
                {run.id === baselineId && <span className="shrink-0 text-xs text-muted-foreground">Baseline</span>}
              </p>
              {/* Out of the flow, so what is drawn never makes its own box larger. */}
              <div className="relative min-h-0 flex-1">
                <div className="absolute inset-0 overflow-hidden">
                  {part?.value !== undefined
                    ? children(part.value, run)
                    : <p className="h-full overflow-auto text-sm text-muted-foreground">{part ? filesDeletedText(run) ?? part.problem : 'Loading…'}</p>}
                </div>
              </div>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function Tip({ x, y, title, rows }: { x: number; y: number; title: string; rows: [name: string, value: string][] }) {
  return (
    <ChartTooltip x={x} y={y} className="rounded-md border border-border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md">
      <p className="font-medium">{title}</p>
      <dl className="mt-1 grid grid-cols-[auto_auto] gap-x-3">
        {rows.map(([name, value]) => (
          <div key={name} className="contents"><dt className="text-muted-foreground">{name}</dt><dd className="text-right font-mono">{value}</dd></div>
        ))}
      </dl>
    </ChartTooltip>
  )
}

/** A bar chart with what is under the pointer; `tip` has its words. */
function Bars({ tip, ...props }: Omit<Parameters<typeof BarChart>[0], 'height'> & { tip: (index: number) => { title: string; rows: [string, string][] } }) {
  const { hover, show, setBox } = useHover<number>()
  return (
    <div ref={setBox} className="relative h-full">
      <BarChart {...props} height="fill" onDatumHover={event => show(event?.datumIndex, event)} />
      {hover && hover.item < props.categories.length && <Tip x={hover.x} y={hover.y} {...tip(hover.item)} />}
    </div>
  )
}

/** About the pixels a name takes at the size of an axis; Chinese, Japanese and Korean letters are twice as wide. */
const nameWidth = (name: string) => [...name].reduce((width, letter) => width + (letter >= '\u1100' ? 12 : 6.5), 0)

interface PartsProps {
  spec: TableSpec
  /** Chosen for some of what has a name in the chart. */
  colors?: Record<string, string>
  tables: RunFile<RunTable>[]
  /** Why a run has no table. */
  failed: RunPart<never>[]
  runs: Run[]
  names: RunNames
}

const Problem = ({ children }: { children: ReactNode }) => <p className="text-sm text-muted-foreground">{children}</p>

function BarParts({ spec, colors, tables, failed, runs, names, stacked }: PartsProps & { stacked: boolean }) {
  const colorOf = useSeriesColor(colors)
  const [hidden, setHidden] = useState<string[]>([])
  // The chart puts its first category at the bottom.
  const drawn = useMemo(() => tableBars(tables, spec, stacked), [tables, spec, stacked])
  const categories = useMemo(() => drawn.categories.toReversed(), [drawn])
  const series = useMemo(() => drawn.series.map((item, i) => ({ ...item, color: colorOf(item.id, i) })), [drawn, colorOf])
  const byRun = useMemo(() => new Map(drawn.parts.flatMap(({ run, value }) => value ? [[run, series.map(item => ({ ...item, values: value.values[item.id].toReversed() }))] as const] : [])), [drawn, series])
  if (drawn.problem) return <Problem>{drawn.problem}</Problem>
  // The number at the end of a bar needs room on an axis that is given.
  const room = stacked ? 1 : 1.5
  return (
    <>
      <RunParts runs={runs} parts={[...drawn.parts, ...failed]} names={names}
        // The chart gives its names half of its width at most, and cuts the front of longer ones.
        width={Math.max(168, 2 * Math.max(...categories.map(nameWidth)) + 30)}
        height={Math.max(110, categories.length * (stacked ? 26 : 8 + 13 * Math.max(1, series.length - hidden.length)) + 45)}>
        {(_, run) => {
          const shown = byRun.get(run.id)!.filter(item => !hidden.includes(item.id))
          return (
            <Bars orientation="horizontal" showValues stacked={stacked} categories={categories} series={shown} formatters={formatters}
              yMin={drawn.min * room} yMax={drawn.max * room || 1}
              tip={index => ({ title: categories[index], rows: shown.map(({ label, values }) => [label, values[index] === null ? '—' : number(values[index]!)]) })} />
          )
        }}
      </RunParts>
      {series.length > 1 && <SeriesToggles series={series} hidden={hidden} onChange={setHidden} />}
    </>
  )
}

const dayFormat: ChartFormatters['time'] = (seconds, { purpose }) =>
  new Date(seconds * 1000).toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: purpose === 'axis' ? undefined : 'numeric' })

/** TimeSeriesChart puts its marks at whole seconds and minutes. Numbers are scaled so that ten to a hundred of those are on the axis. */
function numberAxis(xs: number[]) {
  const span = xs[xs.length - 1] - xs[0]
  const scale = span > 0 ? 10 ** (1 - Math.floor(Math.log10(span))) : 1
  return { xs: xs.map(x => x * scale), time: (x: number) => number(Number((x / scale).toPrecision(12))) }
}

function LineParts({ spec, colors: chosen, tables, failed, runs, names, overlay }: PartsProps & { overlay: boolean }) {
  const colors = useChartColors()
  const colorOf = useSeriesColor(chosen)
  const [hidden, setHidden] = useState<string[]>([])
  const drawn = useMemo(() => tableLines(tables, spec), [tables, spec])
  const { xs, format } = useMemo(() => {
    if (drawn.days) return { xs: drawn.xs, format: { ...formatters, time: dayFormat } }
    if (drawn.time || drawn.xs.length === 0) return { xs: drawn.xs, format: formatters }
    const { xs, time } = numberAxis(drawn.xs)
    return { xs, format: { ...formatters, time } }
  }, [drawn])
  const series = useMemo(() => {
    const items = overlay ? runs.map(run => ({ id: run.id, label: names.labels[run.id] })) : drawn.series
    return items.map((item, i) => ({ ...item, ...(overlay ? colors.line(i) : { color: colorOf(item.id, i) }), width: 2, pointShow: xs.length <= 30 }))
  }, [overlay, runs, names.labels, drawn, colors, colorOf, xs])
  const lines = useMemo(() => {
    type Data = Parameters<typeof TimeSeriesChart>[0]['data']
    const values = drawn.parts.flatMap(part => part.value === undefined ? [] : [part])
    if (!overlay) return new Map(values.map(({ run, value }) => [run, { data: [xs, ...drawn.series.map(({ id }) => value[id])] as Data, series }]))
    const own = new Map(values.map(({ run, value }) => [run, value[spec.y[0]]]))
    return new Map([['', { data: [xs, ...series.flatMap(({ id }) => own.has(id) ? [own.get(id)!] : [])] as Data, series: series.filter(({ id }) => own.has(id)) }]])
  }, [drawn, overlay, xs, series, spec])
  if (drawn.problem) return <Problem>{drawn.problem}</Problem>
  const chart = (id: string, onOpenRun?: (id: string) => void) => (
    // The chart keeps the range it shows when another run's table arrives.
    <TimeSeriesChart key={`${xs.length} ${xs[0]} ${xs[xs.length - 1]} ${lines.get(id)!.series.length}`} {...lines.get(id)!} formatters={format} xShowDate={drawn.time && !drawn.days} legendPosition="none" height="fill"
      {...overlay ? {} : { yMin: drawn.min, yMax: drawn.max }}
      hiddenSeriesIds={hidden} onHiddenSeriesIdsChange={setHidden} onDatumClick={onOpenRun && (event => onOpenRun(event.seriesId))} />
  )
  const without = [...drawn.parts, ...failed].filter(part => part.value === undefined)
  return (
    <>
      {drawn.zone && <Problem>Times are those of the file, at {drawn.zone === 'Z' ? 'UTC' : drawn.zone}.</Problem>}
      {!overlay ? <RunParts runs={runs} parts={[...drawn.parts, ...failed]} names={names} height={120}>{(_, run) => chart(run.id)}</RunParts> : <>
        {without.length > 0 && (
          <ul className="text-sm text-muted-foreground">{without.map(({ run, problem }) => <li key={run}>{names.labels[run]}: {problem}</li>)}</ul>
        )}
        {without.length < runs.length && <div className="relative min-h-25 flex-1"><div className="absolute inset-0">{chart('', names.onOpenRun)}</div></div>}
      </>}
      {series.length > 1 && <SeriesToggles series={series} hidden={hidden} onChange={setHidden} />}
    </>
  )
}

function HistogramParts({ spec, tables, failed, runs, names }: PartsProps) {
  const colors = useChartColors()
  const { parts, edges, shares, max } = useMemo(() => tableHistogram(tables, spec), [tables, spec])
  const bins = useMemo(() => edges.slice(0, -1).map((_, i) => String(i)), [edges])
  const format = shares ? share : number
  const whole = edges.length > 1 && edges[1] - edges[0] === 1 && edges.every(Number.isInteger)
  const edge = (i: number) => fmtField({}, edges[i], 3)
  const histogram: ChartFormatters = useMemo(() => {
    const step = Math.ceil(bins.length / 2)
    return { value: value => format(value), label: bin => Number(bin) % step === 0 ? fmtField({}, edges[Number(bin)], 3) : '' }
  }, [bins, edges, format])
  return (
    <>
      <Problem>{shares ? 'The share of each run’s rows: the runs have different numbers of them.' : 'The number of rows.'} The bins are the same for every run.</Problem>
      <RunParts runs={runs} parts={[...parts, ...failed]} names={names} height={120}>{({ counts, total }) => (
        <Bars categories={bins} series={[{ id: 'rows', label: 'Rows', color: colors.run, values: shares ? counts.map(count => count / total) : counts }]}
          formatters={histogram} yMin={0} yMax={max || 1}
          tip={i => ({
            title: whole ? edge(i) : `${edge(i)} to ${edge(i + 1)}`,
            rows: [['Rows', `${counts[i].toLocaleString()} of ${total.toLocaleString()}`], ['Share', share(counts[i] / total)]],
          })} />
      )}</RunParts>
    </>
  )
}

/** A pie per run; a slice has the same color in each. */
function Pies({ parts, colors, runs, names, format = number }: { parts: RunPart<Slice[]>[]; colors?: Record<string, string>; runs: Run[]; names: RunNames; format?: (value: number) => string }) {
  const colorAt = useSeriesColor(colors)
  const [hidden, setHidden] = useState<string[]>([])
  const series = useMemo(() => sliceSeries(parts).map((item, i) => ({ ...item, color: colorAt(item.id, i) })), [parts, colorAt])
  const colorOf = new Map(series.map(({ id, color }) => [id, color]))
  return (
    <>
      <RunParts runs={runs} parts={parts} names={names} height={120}>{slices => (
        <PieChart slices={slices.map(slice => ({ ...slice, color: colorOf.get(slice.id)! }))} legendPosition="none" height="fill"
          formatters={{ value: format }} hiddenSliceIds={hidden} onHiddenSliceIdsChange={setHidden} />
      )}</RunParts>
      <SeriesToggles series={series} hidden={hidden} onChange={setHidden} />
    </>
  )
}

function CellParts({ spec, tables, failed, runs, names }: PartsProps) {
  const parts = useMemo(() => tableCells(tables, spec), [tables, spec])
  const baseline = tables.find(({ run }) => run === names.baselineId)
  const matched = useMemo(() => new Map(tables.map(({ run, table }) => [run, baseline && baseline.run !== run ? matchRows(table, baseline.table) : undefined])), [tables, baseline])
  return (
    <RunParts runs={runs} parts={[...parts, ...failed]} names={names} height={180} width={256}>{({ table, shown }, run) => {
      const rows = matched.get(run.id)
      const difference = (row: number, column: number) => {
        const { name, type } = table.columns[column]
        const other = rows?.[row]?.[baseline!.table.columns.findIndex(item => item.name === name)]
        const own = table.rows[row][column]
        return type === 'number' && typeof own === 'number' && typeof other === 'number' ? fmtDifference(own - other) : undefined
      }
      return (
        <div className="h-full overflow-auto">
          <table className="w-full text-xs">
            <thead className="sticky top-0 bg-card">
              <tr>{shown.map(i => <th key={i} scope="col" className={`px-2 py-1 font-medium text-muted-foreground ${table.columns[i].type === 'number' ? 'text-right' : 'text-left'}`}>{table.columns[i].name}</th>)}</tr>
            </thead>
            <tbody>
              {table.rows.slice(0, TABLE_ROWS).map((row, at) => (
                <tr key={at} className="border-t border-border">{shown.map(i => {
                  const cell = row[i]
                  const delta = difference(at, i)
                  return (
                    <td key={i} className={`px-2 py-1 ${table.columns[i].type === 'number' ? 'text-right font-mono' : ''}`} title={cell === null ? undefined : String(cell)}>
                      {cell === null ? '—' : typeof cell === 'number' ? number(cell) : cell}
                      {delta !== undefined && <span className="block text-muted-foreground">{`Δ ${delta}`}</span>}
                    </td>
                  )
                })}</tr>
              ))}
            </tbody>
          </table>
          {table.rows.length === 0 && <p className="p-2 text-sm text-muted-foreground">The table has no rows.</p>}
          {table.rows.length > TABLE_ROWS && <p className="p-2 text-sm text-muted-foreground">The first {TABLE_ROWS} of {table.rows.length.toLocaleString()} rows.</p>}
        </div>
      )
    }}</RunParts>
  )
}

/** A chart of the same file of every run. The files are read when it is drawn. */
export function TableChart({ spec, runs, labels, baselineId, onOpenRun }: { spec: ChartSpec & { file: string }; runs: Run[] } & RunNames) {
  const { type, file, x, series } = spec
  const names = { labels, baselineId, onOpenRun }
  const overlay = type === 'line' && spec.y.length === 1 && !series
  const drawn = useMemo(() => overlay ? firstRuns(runs, LINES, baselineId) : sideBySide(runs, baselineId), [runs, overlay, baselineId])
  const queries = useRunTables(drawn, file)
  // An array has another identity each time the panel is read.
  const ids = JSON.stringify(spec.y)
  const table = useMemo((): TableSpec => ({ file, x, y: JSON.parse(ids) as string[], series }), [file, x, ids, series])
  const tables = useMemo(() => drawn.flatMap((run, i) => queries[i]?.data ? [{ run: run.id, table: queries[i].data }] : []), [drawn, queries])
  const failed = drawn.flatMap((run, i): RunPart<never>[] => {
    const query = queries[i]
    return query?.error && !query.data ? [{ run: run.id, problem: `Cannot draw ${file}: ${errorMessage(query.error)}.` }] : []
  })
  if (tables.length === 0 && failed.length < drawn.length) return <Problem>Loading…</Problem>
  const props = { spec: table, colors: spec.colors, tables, failed, runs: drawn, names }
  return (
    <div className="flex h-full min-w-0 flex-col gap-2">
      {runs.length > drawn.length && <Problem>The first {drawn.length} of {runs.length} runs of the table. Sort it to draw others.</Problem>}
      {type === 'line' ? <LineParts {...props} overlay={overlay} />
        : type === 'histogram' ? <HistogramParts {...props} />
        : type === 'pie' ? <Pies parts={[...tablePies(tables, table), ...failed]} colors={spec.colors} runs={drawn} names={names} />
        : type === 'table' ? <CellParts {...props} />
        : <BarParts {...props} stacked={type === 'stacked'} />}
    </div>
  )
}

/** The last values of several metrics as parts of a whole. */
export function MetricPies({ fields, colors, runs, ...names }: { fields: ChartField[]; colors?: Record<string, string>; runs: Run[] } & RunNames) {
  const drawn = useMemo(() => sideBySide(runs, names.baselineId), [runs, names.baselineId])
  const parts = drawn.map((run): RunPart<Slice[]> => {
    const slices = fields.flatMap(field => {
      const value = field.valueOf(run)
      return value === undefined ? [] : [{ id: field.id, label: field.label, value }]
    })
    const missing = fields.filter(field => field.valueOf(run) === undefined).map(field => field.label)
    const problem = missing.length > 0 ? `No value for ${missing.join(', ')}, so there are no shares of a whole.` : pieProblem(slices)
    return problem ? { run: run.id, problem } : { run: run.id, value: slices }
  })
  const unit = fields.every(field => field.unit === fields[0].unit) ? fields[0].unit : undefined
  return (
    <div className="flex h-full min-w-0 flex-col gap-2">
      {runs.length > drawn.length && <Problem>The first {drawn.length} of {runs.length} runs of the table. Sort it to draw others.</Problem>}
      <Pies parts={parts} colors={colors} runs={drawn} names={names} format={value => fmtField({ unit }, value)} />
    </div>
  )
}

