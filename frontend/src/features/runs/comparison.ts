import { fmtMetric } from '@/lib/format'
import type { Run, RunMetricValues } from './types'

export interface Field { id: string; step: string; key: string }

export function comparisonFields(rows: Record<string, Record<string, unknown>>[]) {
  const fields = new Map<string, Field>()
  for (const row of rows) {
    for (const [step, values] of Object.entries(row)) {
      for (const key of Object.keys(values)) {
        const id = JSON.stringify([step, key])
        fields.set(id, { id, step, key })
      }
    }
  }
  return [...fields.values()].sort((a, b) => a.step.localeCompare(b.step) || a.key.localeCompare(b.key))
}

// JSON keeps null, empty strings, booleans and numbers distinct. Object
// order has no meaning for comparison, whereas array order does.
function valueText(values: Record<string, unknown> | undefined, key: string): string | undefined {
  if (!values || !Object.hasOwn(values, key)) return undefined
  return JSON.stringify(values[key], (_, value) =>
    value && typeof value === 'object' && !Array.isArray(value)
      ? Object.fromEntries(Object.entries(value).sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0))
      : value)
}

export type Snapshot = Pick<Run, 'step_inputs'>

export function parameterCell(run: Snapshot, { step, key }: Pick<Field, 'step' | 'key'>) {
  const input = run.step_inputs?.[step]
  const text = valueText(input?.effective, key)
  const original = valueText(input?.defaults, key)
  return { text, original, changed: text !== undefined && text !== original }
}

export function parameterFields(runs: Snapshot[], differencesOnly: boolean) {
  const available = runs.filter(run => run.step_inputs)
  const fields = comparisonFields(available.map(run => Object.fromEntries(
    Object.entries(run.step_inputs!).map(([step, input]) => [step, input.effective]),
  )))
  const varied: Field[] = []
  const constant: Field[] = []
  for (const field of fields) {
    const first = parameterCell(available[0], field).text
    const differs = available.some(run => parameterCell(run, field).text !== first)
    if (differs) varied.push(field)
    else constant.push(field)
  }
  return differencesOnly ? varied : [...varied, ...constant]
}

export function metricDelta(value?: number, baseline?: number) {
  if (value === undefined || baseline === undefined) return undefined
  const delta = value - baseline
  if (!Number.isFinite(delta)) return undefined
  return (delta > 0 ? '+' : '') + fmtMetric(delta)
}

export interface MetricSort { step: string; key: string; order: 'asc' | 'desc' }

/** Rank the displayed snapshot, including during live updates. Match the API's tie order. */
export function sortByMetric<T extends Pick<Run, 'id'>>(
  runs: T[], metrics: Record<string, RunMetricValues>, { step, key, order }: MetricSort,
): T[] {
  const direction = order === 'asc' ? 1 : -1
  return runs.toSorted((a, b) => {
    const left = metrics[a.id]?.[step]?.[key]
    const right = metrics[b.id]?.[step]?.[key]
    if (left === right) return direction * (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
    if (left === undefined) return 1
    if (right === undefined) return -1
    return direction * (left - right)
  })
}

/** The end of a run ID, which tells the runs of one experiment apart. */
const shortRunId = (id: string) => id.slice(-8)

/** What to call each run where they stand side by side: its name, else the end of its ID; both when two share a name. */
export function runLabels(runs: Pick<Run, 'id' | 'name'>[]): Record<string, string> {
  const uses = new Map<string, number>()
  for (const { name } of runs) if (name) uses.set(name, (uses.get(name) ?? 0) + 1)
  return Object.fromEntries(runs.map(({ id, name }) => [id,
    !name ? shortRunId(id) : uses.get(name)! > 1 ? `${name} (${shortRunId(id)})` : name]))
}
