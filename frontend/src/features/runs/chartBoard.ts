// The arranged charts of an experiment, as the API holds them and as DashboardKit does.
import type { DashboardConfig, DashboardInput, PanelInput } from '@loykin/dashboardkit'
import type { ChartField, Curve, Goal, MetricCatalog } from './chart'
import { columnId, columnName, isTableFile } from './tables'
import type { ExperimentChart, RunTableColumn } from './types'

export const BOARD_COLUMNS = 12
/** What the server takes. */
export const MAX_CHARTS = 60
const SIZE = { w: BOARD_COLUMNS / 2, h: 11 }

/** What a chart draws, without its place. */
export type ChartSpec = Pick<ExperimentChart, 'type' | 'title' | 'file' | 'x' | 'y' | 'series' | 'goal' | 'colors'>

/** The most metrics one chart takes, as the server has it. */
export const MAX_METRICS = 10
/** The types that draw several things with names, whose colors can be chosen. */
export const hasColors = (type: ChartSpec['type']) => drawsSeveral(type) || type === 'line'
export const drawsSeveral = (type: ChartSpec['type']) => type === 'stacked' || type === 'grouped' || type === 'pie'

/** What tells one file from others: a run has several of the same name. */
const fileName = (file: string) => file.slice(file.lastIndexOf('/') + 1)

export function chartTitle({ type, title, file, x, y, series }: ChartSpec, fieldOf: MetricCatalog['fieldOf']): string {
  if (title) return title
  if (file) {
    const columns = y.map(columnName).join(', ')
    if (type === 'table' || type === 'output') return fileName(file)
    if (type === 'histogram') return `Distribution of ${columns} (${fileName(file)})`
    return `${columns} by ${[x, series].flatMap(id => id ? [columnName(id)] : []).join(' and ')} (${fileName(file)})`
  }
  const names = y.map(id => fieldOf(id).label).join(', ')
  if (type === 'scatter') return `${names} by ${fieldOf(x ?? '').label}`
  return type === 'curve' ? `${names} over ${x === 'time' ? 'time' : 'records'}` : names
}

/** The charts the page shows by itself, two in a row: what editing starts from. */
export function defaultCharts({ metrics, curves, parameters, metric, x, y, goalOf }: {
  metrics: ChartField[]
  curves: Curve[]
  parameters: ChartField[]
  /** What the page's own selects have chosen. */
  metric?: ChartField
  x?: ChartField
  y?: ChartField
  goalOf: (id: string) => Goal | undefined
}): ExperimentChart[] {
  const specs: ChartSpec[] = [
    ...metrics.map(field => ({ type: 'bars' as const, y: [field.id], goal: goalOf(field.id) })),
    ...curves.map(curve => ({ type: 'curve' as const, y: [curve.id], x: 'record' })),
    ...(metric ? parameters.map(field => ({ type: 'scatter' as const, y: [metric.id], x: field.id })) : []),
    ...(x && y && metrics.length > 1 ? [{ type: 'scatter' as const, y: [y.id], x: x.id }] : []),
  ]
  return specs.slice(0, MAX_CHARTS).map((spec, i) => ({
    ...spec, id: `default-${i + 1}`, layout: { x: i % 2 * SIZE.w, y: Math.floor(i / 2) * SIZE.h, ...SIZE },
  }))
}

/** A spec that became another type keeps its metric when that type can draw it, and gets an axis of its own. */
export function withType(spec: ChartSpec, type: ChartSpec['type'], curves: Curve[], axes: ChartField[]): ChartSpec {
  const drawn = type === 'curve' ? spec.y.find(id => curves.some(curve => curve.id === id)) ?? curves[0]?.id : undefined
  const y = drawsSeveral(type) ? spec.y : [drawn ?? spec.y[0]]
  const x = type === 'curve' ? 'record' : type === 'scatter' ? (axes.find(field => field.id !== y[0]) ?? axes[0])?.id : undefined
  return { type, title: spec.title, y, x, goal: type === 'bars' ? spec.goal : undefined, colors: hasColors(type) ? spec.colors : undefined }
}

/** A chart that shows a file as it is. */
export const plainChart = (file: string): ChartSpec => ({ type: isTableFile(file) ? 'table' : 'output', file, y: [] })

/** The types a table with these columns can be drawn as. */
export function tableTypes(columns: RunTableColumn[]): ChartSpec['type'][] {
  const numbers = columns.filter(column => column.type === 'number').length
  const byCategory = numbers > 0 && columns.length > 1
  const overAxis = numbers > 1 || numbers > 0 && columns.some(column => column.type === 'time')
  return [
    ...(byCategory ? ['stacked' as const, 'grouped' as const] : []),
    ...(overAxis ? ['line' as const] : []),
    ...(numbers > 0 ? ['histogram' as const] : []),
    ...(byCategory ? ['pie' as const] : []),
    'table',
  ]
}

/** A chart of a file that became another type keeps the columns that type can draw, and gets others where it needs them. */
export function withTableType({ title, file, x, y, colors }: ChartSpec, type: ChartSpec['type'], columns: RunTableColumn[]): ChartSpec {
  if (type === 'table') return { type, title, file, y: [] }
  // The row numbers that pandas writes, in a column without a name, are the last choice.
  const named = columns.toSorted((a, b) => Number(/^column \d+$/.test(a.name)) - Number(/^column \d+$/.test(b.name)))
  const numbers = named.filter(column => column.type === 'number').map(column => columnId(column.name))
  const kept = y.filter(id => numbers.includes(id))
  if (type === 'histogram') return { type, title, file, y: [kept[0] ?? numbers[0]] }
  const candidates = type === 'line'
    ? [...columns.filter(column => column.type === 'time'), ...columns.filter(column => column.type === 'number')]
    : [...named.filter(column => column.type !== 'number'), ...named.filter(column => column.type === 'number')]
  const ids = candidates.map(column => columnId(column.name))
  // An axis must leave a number to draw.
  const axis = x && ids.includes(x) ? x : ids.find(id => numbers.some(number => number !== id))!
  const drawn = kept.filter(id => id !== axis)
  const ys = drawn.length > 0 ? drawn : numbers.filter(id => id !== axis).slice(0, 1)
  return { type, title, file, x: axis, y: type === 'pie' ? ys.slice(0, 1) : ys.slice(0, MAX_METRICS), colors }
}

export function specOf(panel: Pick<PanelInput, 'type' | 'title' | 'options'>): ChartSpec {
  const { file, x, y, series, goal, colors } = (panel.options ?? {}) as Omit<ChartSpec, 'type' | 'title'>
  return { type: panel.type as ChartSpec['type'], title: panel.title || undefined, file, x, y, series, goal, colors }
}

export function panelOf({ type, title, ...options }: ChartSpec) {
  return { type, title: title ?? '', options }
}

export function boardConfig(charts: ExperimentChart[]): DashboardInput {
  return {
    schemaVersion: 1, id: 'experiment-charts', title: 'Experiment Charts',
    layout: { cols: BOARD_COLUMNS, rowHeight: 30 },
    panels: charts.map(({ id, layout, ...spec }) => ({ id, gridPos: layout, ...panelOf(spec) })),
  }
}

export function chartsOf(config: DashboardConfig): ExperimentChart[] {
  return config.panels.map(panel => {
    const { x, y, w, h } = panel.gridPos
    return { id: panel.id, ...specOf(panel), layout: { x, y, w, h } }
  })
}

/** A new chart goes below the others. */
export function newPanel(config: DashboardConfig, spec: ChartSpec): PanelInput & { id: string } {
  const y = Math.max(0, ...config.panels.map(({ gridPos }) => gridPos.y + gridPos.h))
  return { id: crypto.randomUUID(), gridPos: { x: 0, y, ...SIZE }, ...panelOf(spec) }
}
