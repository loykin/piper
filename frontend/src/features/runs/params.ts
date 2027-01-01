import { parseExactJSON } from '@/lib/exactNumbers'

/**
 * The parameter values given for a run itself (`params_json`), not those of its
 * template, as text: a value that is not a string is its JSON, as a step gets it.
 */
export function parseParams(json?: string): Record<string, string> {
  if (!json) return {}
  try {
    return Object.fromEntries(Object.entries(parseExactJSON(json) as Record<string, unknown>)
      .map(([name, value]) => [name, typeof value === 'string' ? value : JSON.stringify(value)]))
  } catch { return {} }
}
