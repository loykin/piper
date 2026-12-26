/** The parameter values given for a run itself (`params_json`), not those of its template. */
export function parseParams(json?: string): Record<string, unknown> {
  if (!json) return {}
  try { return JSON.parse(json) as Record<string, unknown> } catch { return {} }
}
