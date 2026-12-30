// The trials of a sweep: the JSON text, which is what Create sends, and the
// table's runs read from it. A JSON edit reads the runs again; a table edit
// writes the whole text again. Nothing else changes either of them.
import type { SweepTrial } from '@/features/runs/types'
import { parameterValue, valueText, type TemplateParam } from './params'

/** One run of the table: its name, and what was entered by parameter name. */
export interface TrialRow {
  name: string
  params: Record<string, { text: string; value: unknown }>
}

export interface TrialsDraft {
  json: string
  /** The last readable text's, while `error` is set. */
  runs: TrialRow[]
  /** Why `json` is no list of trials; '' when it is. */
  error: string
}

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

const isTrial = (item: unknown): item is SweepTrial => isObject(item) && isObject(item.params) &&
  (item.name === undefined || typeof item.name === 'string') &&
  Object.keys(item).every(key => key === 'name' || key === 'params')

/** The runs a text stands for; throws what is wrong with it. */
export function parseTrials(json: string): SweepTrial[] {
  let trials: unknown
  try { trials = JSON.parse(json) } catch { throw new Error('Enter valid JSON.') }
  if (!Array.isArray(trials) || trials.length === 0 || !trials.every(isTrial)) {
    throw new Error('Enter a non-empty JSON array of runs, each {"params": {…}} with an optional "name".')
  }
  return trials
}

/** The template's parameters, then the names only the trials have. */
export function trialParameters(params: TemplateParam[], runs: TrialRow[]): TemplateParam[] {
  const known = new Set(params.map(param => param.name))
  const others = new Set(runs.flatMap(run => Object.keys(run.params)).filter(name => !known.has(name)))
  return [...params, ...[...others].map(name => ({ name, values: [], isText: false }))]
}

/** A run that inherits each task's own defaults. */
export const blankRun: TrialRow = { name: '', params: {} }

export function newTrials(): TrialsDraft {
  return trialsFromRuns([blankRun])
}

export function trialsFromJson(json: string, last: TrialsDraft, params: TemplateParam[]): TrialsDraft {
  try {
    const texts = new Set(params.filter(param => param.isText).map(param => param.name))
    const runs = parseTrials(json).map((trial): TrialRow => ({
      name: trial.name ?? '',
      params: Object.fromEntries(Object.entries(trial.params)
        .map(([name, value]) => [name, { text: valueText(value, texts.has(name)), value }])),
    }))
    return { json, runs, error: '' }
  } catch (cause) {
    return { json, runs: last.runs, error: (cause as Error).message }
  }
}

/** Interpret only the edited cell. Other JSON values retain their original types. */
export function editTrial(draft: TrialsDraft, index: number, param: TemplateParam, text: string): TrialsDraft {
  const params = { ...draft.runs[index].params }
  if (text === '') delete params[param.name]
  else params[param.name] = { text, value: parameterValue(text, param.isText) }
  return trialsFromRuns(draft.runs.map((run, i) => i === index ? { ...run, params } : run))
}

export function renameTrial(draft: TrialsDraft, index: number, name: string): TrialsDraft {
  return trialsFromRuns(draft.runs.map((run, i) => i === index ? { ...run, name } : run))
}

export function trialsFromRuns(runs: TrialRow[]): TrialsDraft {
  const lines = runs.map(({ name, params }) => {
    const pairs = Object.entries(params).map(([key, cell]) => `${JSON.stringify(key)}: ${JSON.stringify(cell.value)}`)
    return `  {${name ? `"name": ${JSON.stringify(name)}, ` : ''}"params": {${pairs.join(', ')}}}`
  })
  return { json: `[\n${lines.join(',\n')}\n]`, runs, error: '' }
}
