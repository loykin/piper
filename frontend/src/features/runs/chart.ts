import { fmtDifference, fmtWithUnit } from '@/lib/unit'
import { comparisonFields, parameterCell, type Snapshot } from './comparison'
import type { MetricDefinition, Run, RunMetric, RunMetricValues } from './types'

type ComparedRun = Snapshot & Pick<Run, 'id'>
type MetricsById = Record<string, RunMetricValues>

/** A number each run has: a metric, or a parameter given as a number. */
export interface ChartField {
  /** `metric:step/key` or `param:step/key`, as the page's URL holds it. A step name has no slash. */
  id: string
  step: string
  key: string
  label: string
  /** What the pipeline declares of the metric. */
  description?: string
  unit?: string
  goal?: Goal
  valueOf: (run: ComparedRun) => number | undefined
}

/** A value of the field with its unit; an axis asks for more digits than people read. */
export const fmtField = (field: Pick<ChartField, 'unit'>, value: number, digits?: number) => fmtWithUnit(value, field.unit, digits)

/** The value minus the baseline's, when both have one. */
export function fieldDelta(field: Pick<ChartField, 'unit'>, value?: number, baseline?: number): string | undefined {
  if (value === undefined || baseline === undefined || !Number.isFinite(value - baseline)) return undefined
  return fmtDifference(value - baseline, field.unit)
}

function partsOf(id: string) {
  const name = id.slice(id.indexOf(':') + 1)
  const slash = name.indexOf('/')
  return { step: name.slice(0, slash), key: name.slice(slash + 1), name }
}

function parameterField(id: string): ChartField {
  const { step, key, name } = partsOf(id)
  return {
    id, step, key, label: name,
    valueOf: run => {
      const value = run.step_inputs?.[step]?.effective[key]
      return typeof value === 'number' || typeof value === 'bigint' ? Number(value) : undefined
    },
  }
}

/** What the metrics of runs, the newest first, mean: of a name that several declare, what the newest says. */
export function metricDefinitions(runs: Pick<Run, 'metric_definitions'>[]): MetricDefinition[] {
  const byName = new Map<string, MetricDefinition>()
  for (const definition of runs.flatMap(run => run.metric_definitions ?? [])) {
    if (!byName.has(definition.name)) byName.set(definition.name, definition)
  }
  return [...byName.values()]
}

/** The metrics of some runs: the declared ones first, in the order declared. */
export interface MetricCatalog {
  metrics: ChartField[]
  /** The field an id names, also when no run has it any more. */
  fieldOf: (id: string) => ChartField
}

export function metricCatalog(metricsById: MetricsById, definitions: MetricDefinition[] = []): MetricCatalog {
  const recorded = comparisonFields(Object.values(metricsById)).map(({ step, key }) => `metric:${step}/${key}`)
  const steps = new Set(recorded.map(id => partsOf(id).step))
  const definedAt = (name: string) => definitions.findIndex(definition => definition.name === name)
  /** What is declared for the one step goes before what is declared for the name. */
  const placeOf = (id: string) => {
    const { name, key } = partsOf(id)
    const own = definedAt(name)
    return own >= 0 ? own : definedAt(key)
  }
  const labels = recorded.map(id => definitions[placeOf(id)]?.label)
  const fieldOf = (id: string): ChartField => {
    if (!id.startsWith('metric:')) return parameterField(id)
    const { step, key, name } = partsOf(id)
    const { label, description, unit, goal } = definitions[placeOf(id)] ?? { name }
    // The step is named only where it tells two metrics apart.
    const alone = label ? labels.filter(other => other === label).length <= 1 : steps.size === 0 || steps.size === 1 && steps.has(step)
    return { id, step, key, label: alone ? label ?? key : `${step}/${label ?? key}`, description, unit, goal, valueOf: run => metricsById[run.id]?.[step]?.[key] }
  }
  const last = (place: number) => place < 0 ? definitions.length : place
  return { fieldOf, metrics: recorded.toSorted((a, b) => last(placeOf(a)) - last(placeOf(b))).map(fieldOf) }
}

/** The parameters that are a number in some run and differ between runs: the others tell nothing on an axis. */
export function parameterAxes(runs: ComparedRun[]): ChartField[] {
  return comparisonFields(runs.map(run => Object.fromEntries(
    Object.entries(run.step_inputs ?? {}).map(([step, input]) => [step, input.effective]),
  ))).map(({ step, key }) => parameterField(`param:${step}/${key}`)).filter(field => new Set(runs.map(field.valueOf).filter(value => value !== undefined)).size > 1)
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

/** What the pipeline declares, or a first guess from the metric's name. The page shows it and lets it change. */
export function goalOfField({ id, goal }: Pick<ChartField, 'id' | 'goal'>): Goal {
  if (goal) return goal
  const words = id.slice(id.lastIndexOf('/') + 1).split(/[^A-Za-z0-9]+|(?<=[a-z])(?=[A-Z])/).map(word => word.toLowerCase())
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

const SIDE_BY_SIDE = 6

/** The runs that fit next to each other. The baseline goes first, so the others are read against it. */
export function sideBySide<T extends ComparedRun>(runs: T[], baselineId?: string): T[] {
  return firstRuns(runs, SIDE_BY_SIDE, baselineId).toSorted((a, b) => Number(b.id === baselineId) - Number(a.id === baselineId))
}

export interface CurvePoint { value: number; /** Seconds since the run's first value of the metric. */ time: number }
export interface Curve { id: string; label: string; unit?: string; points: Record<string, CurvePoint[]> }

/** The metrics some run recorded more than once, with each run's values in the order it recorded them. */
export function curves(history: Record<string, Pick<RunMetric, 'step_name' | 'key' | 'value' | 'ts'>[]>, { metrics, fieldOf }: MetricCatalog): Curve[] {
  const byId = new Map<string, Curve>()
  for (const [runId, records] of Object.entries(history)) {
    const started = new Map<string, number>()
    for (const { step_name, key, value, ts } of records) {
      const id = `metric:${step_name}/${key}`
      const curve = byId.get(id) ?? { id, label: '', points: {} }
      byId.set(id, curve)
      const at = Date.parse(ts) / 1000
      if (!started.has(id)) started.set(id, at)
      ;(curve.points[runId] ??= []).push({ value, time: Math.max(0, at - started.get(id)!) })
    }
  }
  const placeOf = ({ id }: Curve) => (metrics.findIndex(field => field.id === id) + 1) || metrics.length + 1
  return [...byId.values()]
    .filter(curve => Object.values(curve.points).some(points => points.length > 1))
    .map(curve => { const { label, unit } = fieldOf(curve.id); return { ...curve, label, unit } })
    .sort((a, b) => placeOf(a) - placeOf(b))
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
