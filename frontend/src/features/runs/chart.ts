import { comparisonFields, parameterCell, type Snapshot } from './comparison'
import type { Run, RunMetric, RunMetricValues } from './types'

type ComparedRun = Snapshot & Pick<Run, 'id'>
type MetricsById = Record<string, RunMetricValues>

/** A number each run has: a metric, or a parameter given as a number. */
export interface ChartField {
  /** `metric:step/key` or `param:step/key`, as the page's URL holds it. A step name has no slash. */
  id: string
  label: string
  valueOf: (run: ComparedRun) => number | undefined
}

/** The field an id names, also when no run has it any more. */
export function fieldOf(id: string, metricsById: MetricsById): ChartField {
  const label = id.slice(id.indexOf(':') + 1)
  const [step, key] = [label.slice(0, label.indexOf('/')), label.slice(label.indexOf('/') + 1)]
  return {
    id, label,
    valueOf: id.startsWith('metric:') ? run => metricsById[run.id]?.[step]?.[key] : run => {
      const value = run.step_inputs?.[step]?.effective[key]
      return typeof value === 'number' ? value : undefined
    },
  }
}

export function metricFields(metricsById: MetricsById): ChartField[] {
  return comparisonFields(Object.values(metricsById)).map(({ step, key }) => fieldOf(`metric:${step}/${key}`, metricsById))
}

/** The parameters that are a number in some run and differ between runs: the others tell nothing on an axis. */
export function parameterAxes(runs: ComparedRun[]): ChartField[] {
  return comparisonFields(runs.map(run => Object.fromEntries(
    Object.entries(run.step_inputs ?? {}).map(([step, input]) => [step, input.effective]),
  ))).map(({ step, key }) => fieldOf(`param:${step}/${key}`, {})).filter(field => new Set(runs.map(field.valueOf).filter(value => value !== undefined)).size > 1)
}

/** Each run's value, or its difference from the baseline's when that has one. A run without the metric stays null. */
export function barValues(runs: ComparedRun[], field: ChartField, baselineId?: string): { relative: boolean; values: (number | null)[] } {
  const baseline = runs.find(run => run.id === baselineId)
  const from = baseline && field.valueOf(baseline)
  return {
    relative: from !== undefined,
    values: runs.map(run => {
      const value = field.valueOf(run)
      return value === undefined ? null : value - (from ?? 0)
    }),
  }
}

export interface ChartPoint<T> { run: T; x: number; y: number }

/** The runs that have both values, in run order. */
export function scatterPoints<T extends ComparedRun>(runs: T[], x: ChartField, y: ChartField): ChartPoint<T>[] {
  return runs.flatMap(run => {
    const [px, py] = [x.valueOf(run), y.valueOf(run)]
    return px === undefined || py === undefined ? [] : [{ run, x: px, y: py }]
  })
}

/** What a run was given that others were not, for a tooltip. */
export function runInputs(run: ComparedRun, varied: { id: string; step: string; key: string }[]): [name: string, value: string][] {
  return varied.flatMap(field => {
    const { text } = parameterCell(run, field)
    return text === undefined ? [] : [[`${field.step}/${field.key}`, text] as [string, string]]
  })
}

/** Which end of a metric is good. */
export type Goal = 'lowest' | 'highest'

/** A first guess from the metric's name, which the page shows and lets change. */
export function guessGoal(field: ChartField): Goal {
  const words = field.id.slice(field.id.lastIndexOf('/') + 1).split(/[^A-Za-z0-9]+|(?<=[a-z])(?=[A-Z])/).map(word => word.toLowerCase())
  return words.some(word => /^(.*loss|errors?|err|r?mse|mae|mape|perplexity|latency|duration)$/.test(word)) ? 'lowest' : 'highest'
}

/** The runs from the best value on, equal ones in the order given and those without a value last. */
export function rankRuns<T extends ComparedRun>(runs: T[], field: ChartField, goal: Goal): T[] {
  const direction = goal === 'lowest' ? 1 : -1
  return runs.toSorted((a, b) => {
    const [left, right] = [field.valueOf(a), field.valueOf(b)]
    if (left === undefined || right === undefined) return Number(left === undefined) - Number(right === undefined)
    return direction * (left - right)
  })
}

/** The runs a chart of ranked runs shows: the first `limit`, with the baseline in place of the last when it is not among them. */
export function firstRuns<T extends ComparedRun>(ranked: T[], limit: number, baselineId?: string): T[] {
  const first = ranked.slice(0, limit)
  const baseline = ranked.find(run => run.id === baselineId)
  return !baseline || first.includes(baseline) ? first : [...first.slice(0, -1), baseline]
}

export interface CurvePoint { value: number; /** Seconds since the run's first value of the metric. */ time: number }
export interface Curve { id: string; label: string; points: Record<string, CurvePoint[]> }

/** The metrics some run recorded more than once, with each run's values in the order it recorded them. */
export function curves(history: Record<string, Pick<RunMetric, 'step_name' | 'key' | 'value' | 'ts'>[]>): Curve[] {
  const byId = new Map<string, Curve>()
  for (const [runId, records] of Object.entries(history)) {
    const started = new Map<string, number>()
    for (const { step_name, key, value, ts } of records) {
      const id = `metric:${step_name}/${key}`
      const curve = byId.get(id) ?? { id, label: `${step_name}/${key}`, points: {} }
      byId.set(id, curve)
      const at = Date.parse(ts) / 1000
      if (!started.has(id)) started.set(id, at)
      ;(curve.points[runId] ??= []).push({ value, time: Math.max(0, at - started.get(id)!) })
    }
  }
  return [...byId.values()]
    .filter(curve => Object.values(curve.points).some(points => points.length > 1))
    .sort((a, b) => a.label.localeCompare(b.label))
}

/** The lines of a curve on one horizontal axis: the record's number, or the time. A run without a value at an x has null there. */
export function curveLines(curve: Curve, runIds: string[], axis: 'record' | 'time'): { xs: number[]; lines: (number | null)[][] } {
  if (axis === 'record') {
    const length = Math.max(0, ...runIds.map(id => curve.points[id].length))
    const xs = Array.from({ length }, (_, i) => i + 1)
    return { xs, lines: runIds.map(id => xs.map((_, i) => curve.points[id][i]?.value ?? null)) }
  }
  const byTime = runIds.map(id => new Map(curve.points[id].map(point => [point.time, point.value])))
  const xs = [...new Set(byTime.flatMap(values => [...values.keys()]))].sort((a, b) => a - b)
  return { xs, lines: byTime.map(values => xs.map(x => values.get(x) ?? null)) }
}
