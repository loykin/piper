import { comparisonFields, parameterCell, type Snapshot } from './comparison'
import type { Run, RunMetricValues } from './types'

type ComparedRun = Snapshot & Pick<Run, 'id'>
type MetricsById = Record<string, RunMetricValues>

/** A number each run has: a metric, or a parameter given as a number. */
export interface ChartField {
  /** `metric:step/key` or `param:step/key`, as the page's URL holds it. A step name has no slash. */
  id: string
  label: string
  valueOf: (run: ComparedRun) => number | undefined
}

export function metricFields(metricsById: MetricsById): ChartField[] {
  return comparisonFields(Object.values(metricsById)).map(({ step, key }) => ({
    id: `metric:${step}/${key}`,
    label: `${step}/${key}`,
    valueOf: run => metricsById[run.id]?.[step]?.[key],
  }))
}

/** The parameters that are a number in some run and differ between runs: the others tell nothing on an axis. */
export function parameterAxes(runs: ComparedRun[]): ChartField[] {
  return comparisonFields(runs.map(run => Object.fromEntries(
    Object.entries(run.step_inputs ?? {}).map(([step, input]) => [step, input.effective]),
  ))).map(({ step, key }) => ({
    id: `param:${step}/${key}`,
    label: `${step}/${key}`,
    valueOf: (run: ComparedRun) => {
      const value = run.step_inputs?.[step]?.effective[key]
      return typeof value === 'number' ? value : undefined
    },
  })).filter(field => new Set(runs.map(field.valueOf).filter(value => value !== undefined)).size > 1)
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
