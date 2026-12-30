import { parse as parseYAML } from 'yaml'

export interface TemplateParam {
  name: string
  /** The values the template's tasks give it, as `valueText` writes them; more than one when they differ. */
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
  return [...params].map(([name, values]) => {
    const isText = values.every(value => typeof value === 'string')
    return { name, values: [...new Set(values.map(value => valueText(value, isText) || '""'))], isText }
  })
}

/** What a run is started with: the entered values, without the fields left empty. */
export function runParams(params: TemplateParam[], entered: Record<string, string>): Record<string, unknown> {
  return Object.fromEntries(params
    .filter(({ name }) => entered[name])
    .map(({ name, isText }) => [name, parameterValue(entered[name], isText)]))
}

/** A value as a field holds it: `parameterValue` reads it back. Where not every value is a
 *  string, one that would read as something else, such as "3" or "", keeps its quotes. */
export function valueText(value: unknown, isText: boolean): string {
  if (typeof value !== 'string') return JSON.stringify(value)
  return isText || (value !== '' && parameterValue(value, false) === value) ? value : JSON.stringify(value)
}

/** The number, boolean, list or object that text is in JSON, as the fields show them; else the text. */
export function parameterValue(text: string, isText: boolean): unknown {
  if (isText) return text
  try { return JSON.parse(text) } catch { return text }
}
