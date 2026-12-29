// The trials of a sweep: the JSON text, which is what Create sends, and the
// table's rows read from it. A JSON edit reads the rows again; a table edit
// writes the whole text again. Nothing else changes either of them.
import { runParams, type TemplateParam } from './params'

export interface TrialsDraft {
  json: string
  /** What was entered per run, by parameter name (the last readable text's, while `error` is set). */
  rows: Record<string, string>[]
  /** Why `json` is no list of trials; '' when it is. */
  error: string
}

type Trial = Record<string, unknown>

/** The runs a text stands for; throws what is wrong with it. */
export function parseTrials(json: string): Trial[] {
  let trials: unknown
  try { trials = JSON.parse(json) } catch { throw new Error('Enter valid JSON.') }
  if (!Array.isArray(trials) || trials.length === 0 || trials.some(item => typeof item !== 'object' || item == null || Array.isArray(item))) {
    throw new Error('Enter a non-empty JSON array of parameter objects.')
  }
  return trials as Trial[]
}

/** The template's parameters, then the names only the trials have. */
export function trialColumns(params: TemplateParam[], rows: TrialsDraft['rows']): TemplateParam[] {
  const known = new Set(params.map(param => param.name))
  const others = new Set(rows.flatMap(row => Object.keys(row)).filter(name => !known.has(name)))
  return [...params, ...[...others].map(name => ({ name, values: [], isText: false }))]
}

/** One run with the template's own values, to start from. */
export function newTrials(params: TemplateParam[]): TrialsDraft {
  return trialsFromRows(params, [Object.fromEntries(params
    .filter(param => param.values.length === 1)
    .map(param => [param.name, param.values[0]]))])
}

export function trialsFromJson(json: string, last: TrialsDraft): TrialsDraft {
  try {
    const rows = parseTrials(json).map(trial => Object.fromEntries(Object.entries(trial)
      .map(([name, value]) => [name, typeof value === 'string' ? value : JSON.stringify(value)])))
    return { json, rows, error: '' }
  } catch (cause) {
    return { json, rows: last.rows, error: (cause as Error).message }
  }
}

export function trialsFromRows(params: TemplateParam[], rows: TrialsDraft['rows']): TrialsDraft {
  const columns = trialColumns(params, rows)
  const lines = rows.map(row => {
    const pairs = Object.entries(runParams(columns, row)).map(([name, value]) => `${JSON.stringify(name)}: ${JSON.stringify(value)}`)
    return `  {${pairs.join(', ')}}`
  })
  return { json: `[\n${lines.join(',\n')}\n]`, rows, error: '' }
}
