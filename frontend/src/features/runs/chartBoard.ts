// The arranged charts of an experiment, as the API holds them and as DashboardKit does.
import type { DashboardConfig, DashboardInput, PanelInput } from '@loykin/dashboardkit'
import type { ChartField, Curve, Goal, MetricCatalog } from './chart'
import type { ExperimentChart } from './types'

export const BOARD_COLUMNS = 12
/** What the server takes. */
export const MAX_CHARTS = 60
const SIZE = { w: BOARD_COLUMNS / 2, h: 11 }

/** What a chart draws, without its place. */
export type ChartSpec = Pick<ExperimentChart, 'type' | 'title' | 'x' | 'y' | 'goal'>

/** The most metrics one chart takes, as the server has it. */
export const MAX_METRICS = 10
export const drawsSeveral = (type: ChartSpec['type']) => type === 'stacked' || type === 'grouped'

export function chartTitle({ type, title, x, y }: ChartSpec, fieldOf: MetricCatalog['fieldOf']): string {
  if (title) return title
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
  metric: ChartField
  x: ChartField
  y: ChartField
  goalOf: (id: string) => Goal | undefined
}): ExperimentChart[] {
  const specs: ChartSpec[] = [
    ...metrics.map(field => ({ type: 'bars' as const, y: [field.id], goal: goalOf(field.id) })),
    ...curves.map(curve => ({ type: 'curve' as const, y: [curve.id], x: 'record' })),
    ...parameters.map(field => ({ type: 'scatter' as const, y: [metric.id], x: field.id })),
    ...(metrics.length > 1 ? [{ type: 'scatter' as const, y: [y.id], x: x.id }] : []),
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
  return { type, title: spec.title, y, x, goal: type === 'bars' ? spec.goal : undefined }
}

export function specOf(panel: Pick<PanelInput, 'type' | 'title' | 'options'>): ChartSpec {
  const { x, y, goal } = (panel.options ?? {}) as Pick<ChartSpec, 'x' | 'y' | 'goal'>
  return { type: panel.type as ChartSpec['type'], title: panel.title || undefined, x, y, goal }
}

export function panelOf({ type, title, x, y, goal }: ChartSpec) {
  return { type, title: title ?? '', options: { x, y, goal } }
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
