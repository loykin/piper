// The trials of a sweep: the JSON text, which is what Create sends, and the
// table's runs read from it. A JSON edit reads the runs again; a table edit
// writes the whole text again. Nothing else changes either of them.
import { parameterValue, valueText, type TemplateParam } from './params'

export interface TrialsDraft {
  json: string
  /** What was entered per run, by parameter name (the last readable text's, while `error` is set). */
  runs: Record<string, { text: string; value: unknown }>[]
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
export function trialParameters(params: TemplateParam[], runs: TrialsDraft['runs']): TemplateParam[] {
  const known = new Set(params.map(param => param.name))
  const others = new Set(runs.flatMap(row => Object.keys(row)).filter(name => !known.has(name)))
  return [...params, ...[...others].map(name => ({ name, values: [], isText: false }))]
}

/** A blank run inherits each task's own defaults. */
export function newTrials(): TrialsDraft {
  return trialsFromRuns([{}])
}

export function trialsFromJson(json: string, last: TrialsDraft, params: TemplateParam[]): TrialsDraft {
  try {
    const texts = new Set(params.filter(param => param.isText).map(param => param.name))
    const runs = parseTrials(json).map(trial => Object.fromEntries(Object.entries(trial)
      .map(([name, value]) => [name, { text: valueText(value, texts.has(name)), value }])))
    return { json, runs, error: '' }
  } catch (cause) {
    return { json, runs: last.runs, error: (cause as Error).message }
  }
}

/** Interpret only the edited cell. Other JSON values retain their original types. */
export function editTrial(draft: TrialsDraft, index: number, param: TemplateParam, text: string): TrialsDraft {
  const runs = [...draft.runs]
  const run = runs[index]
  if (text === '') {
    runs[index] = { ...run }
    delete runs[index][param.name]
  } else {
    runs[index] = { ...run, [param.name]: { text, value: parameterValue(text, param.isText) } }
  }
  return trialsFromRuns(runs)
}

export function trialsFromRuns(runs: TrialsDraft['runs']): TrialsDraft {
  const lines = runs.map(run => {
    const pairs = Object.entries(run).map(([name, cell]) => `${JSON.stringify(name)}: ${JSON.stringify(cell.value)}`)
    return `  {${pairs.join(', ')}}`
  })
  return { json: `[\n${lines.join(',\n')}\n]`, runs, error: '' }
}
