import { parse as parseYAML } from 'yaml'

export interface TemplateParam {
  name: string
  /** The values the template's tasks give it; more than one when they differ. */
  values: string[]
  /** Every one of them is a string, so an entered value is one too. */
  isText: boolean
}

/** The parameters of a template's tasks, by name. */
export function templateParams(yaml: string): TemplateParam[] {
  const document = parseYAML(yaml, { stringKeys: true }) as {
    spec?: { steps?: { params?: Record<string, unknown> | null }[] }
  } | null
  const params = new Map<string, unknown[]>()
  for (const step of document?.spec?.steps ?? []) {
    for (const [name, value] of Object.entries(step.params ?? {})) {
      params.set(name, [...params.get(name) ?? [], value])
    }
  }
  return [...params].map(([name, values]) => ({
    name,
    values: [...new Set(values.map(value => typeof value === 'string' ? value : JSON.stringify(value)))],
    isText: values.every(value => typeof value === 'string'),
  }))
}

/** What a run is started with: the entered values, without the fields left empty. */
export function runParams(params: TemplateParam[], entered: Record<string, string>): Record<string, unknown> {
  return Object.fromEntries(params
    .filter(({ name }) => entered[name])
    .map(({ name, isText }) => [name, parameterValue(entered[name], isText)]))
}

/** The number, boolean, list or object that text is in JSON, as the fields show them; else the text. */
export function parameterValue(text: string, isText: boolean): unknown {
  if (isText) return text
  try { return JSON.parse(text) } catch { return text }
}
