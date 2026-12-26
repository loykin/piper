import { parse as parseYAML } from 'yaml'

const JSON_SCALAR = /^(?:true|false|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][-+]?\d+)?)$/

/** Whether a typed parameter is a number or boolean, which the step's params file keeps as one; any other text is a string. */
export function isJSONScalar(text: string): boolean {
  return JSON_SCALAR.test(text)
}

export interface TemplateParam {
  name: string
  /** The values the template's tasks give it; more than one when they differ. */
  values: string[]
}

/** The parameters of a template's tasks, by name. */
export function templateParams(yaml: string): TemplateParam[] {
  const document = parseYAML(yaml, { stringKeys: true }) as {
    spec?: { steps?: { params?: Record<string, unknown> | null }[] }
  } | null
  const values = new Map<string, Set<string>>()
  for (const step of document?.spec?.steps ?? []) {
    for (const [name, value] of Object.entries(step.params ?? {})) {
      const known = values.get(name) ?? new Set()
      values.set(name, known.add(typeof value === 'string' ? value : JSON.stringify(value)))
    }
  }
  return [...values].map(([name, known]) => ({ name, values: [...known] }))
}

/** What a run is started with: the entered values, without the fields left empty. */
export function runParams(entered: Record<string, string>): Record<string, unknown> {
  return Object.fromEntries(Object.entries(entered)
    .filter(([, text]) => text !== '')
    .map(([name, text]) => [name, isJSONScalar(text) ? JSON.parse(text) as unknown : text]))
}
