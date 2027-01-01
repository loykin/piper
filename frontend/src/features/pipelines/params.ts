import { parseExactJSON, parseExactYAML } from '@/lib/exactNumbers'

/** What spec.parameters says of a parameter. The server checks it; here it is only shown. */
export interface ParamDeclaration {
  description?: string
  type?: string
  min?: number
  max?: number
  choices?: unknown[]
}

export interface TemplateParam {
  name: string
  /** The values the template's tasks give it, as `valueText` writes them; more than one when they differ. */
  values: string[]
  /** Every one of them is a string, so an entered value is one too. */
  isText: boolean
  declared?: ParamDeclaration
}

/** The parameters of a template by name: the declared ones, then those only its tasks have. */
export function templateParams(yaml: string): TemplateParam[] {
  const document = parseExactYAML(yaml, { stringKeys: true }) as {
    spec?: { parameters?: Record<string, ParamDeclaration | null> | null, steps?: { params?: Record<string, unknown> | null }[] }
  } | null
  const declarations = document?.spec?.parameters ?? {}
  const params = new Map<string, unknown[]>(Object.keys(declarations).map(name => [name, []]))
  for (const step of document?.spec?.steps ?? []) {
    for (const [name, value] of Object.entries(step.params ?? {})) {
      params.set(name, [...params.get(name) ?? [], value])
    }
  }
  return [...params].map(([name, values]) => {
    const declared = Object.hasOwn(declarations, name) ? declarations[name] ?? {} : undefined
    const isText = declared?.type ? declared.type === 'string' : values.length > 0 && values.every(value => typeof value === 'string')
    return { name, values: [...new Set(values.map(value => valueText(value, isText) || '""'))], isText, ...(declared && { declared }) }
  })
}

/** The values to choose from, as `valueText` writes them; none when any value can be entered. */
export function paramChoices({ declared, isText }: TemplateParam): string[] {
  const choices = declared?.choices ?? (declared?.type === 'boolean' ? [true, false] : [])
  return choices.map(value => valueText(value, isText))
}

/** What the template says of a parameter: its description, and the values it takes unless a list offers them. */
export function paramHint(param: TemplateParam, listed: boolean): string {
  const { description, type, min, max } = param.declared ?? {}
  const choices = paramChoices(param)
  const range = min !== undefined && max !== undefined ? `${min} to ${max}` : min !== undefined ? `at least ${min}` : max !== undefined ? `at most ${max}` : ''
  const values = choices.length > 0 ? (listed ? '' : `one of ${choices.join(', ')}`) : [type, range].filter(Boolean).join(', ')
  return [description, values && `Takes ${values}.`].filter(Boolean).join(' ')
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
  try { return parseExactJSON(text) } catch { return text }
}
