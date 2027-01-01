import type { PipelineKeyValueDraft } from './editor'

const NUMBER = /^-?(?:\d[\d_]*\.?[\d_]*|\.\d[\d_]*)(?:[eE][-+]?\d+)?$/

/** A Python literal as the text of a parameter field; null for one a field cannot hold. */
function literalText(text: string): string | null {
  if (text === 'True' || text === 'False') return text.toLowerCase()
  if (/^-?\d[\d_]*$/.test(text)) return String(BigInt(text.replaceAll('_', '')))
  if (NUMBER.test(text)) return String(Number(text.replaceAll('_', '')))
  const quoted = /^(['"])((?:(?!\1)[^\\])*)\1$/.exec(text)
  // A field reads "3" and "true" as a number and a boolean, so the string would lose its type.
  return quoted && !/^(?:true|false)$/.test(quoted[2]) && !NUMBER.test(quoted[2]) ? quoted[2] : null
}

/**
 * The names and default values a notebook's `parameters` cells assign, one
 * `name = value` per line. `skipped` names those whose value is not a plain
 * number, boolean or string.
 */
export function notebookParams(sources: string[]): { params: PipelineKeyValueDraft[], skipped: string[] } {
  const found = new Map<string, string | null>()
  for (const line of sources.join('\n').split('\n')) {
    const assignment = /^([A-Za-z_]\w*)\s*(?::[^=]+)?=(?!=)\s*(.*)$/.exec(line)
    if (!assignment) continue
    const value = /^(?:'[^']*'|"[^"]*"|[^#'"])*/.exec(assignment[2])?.[0] ?? ''
    const comment = assignment[2].slice(value.length)
    found.set(assignment[1], comment && !comment.startsWith('#') ? null : literalText(value.trim()))
  }
  return {
    params: [...found].flatMap(([key, value]) => value === null ? [] : [{ key, value }]),
    skipped: [...found].flatMap(([key, value]) => value === null ? [key] : []),
  }
}

/** The task's parameters with the notebook's added; one that is already there keeps its value. */
export function mergeParams(current: PipelineKeyValueDraft[], found: PipelineKeyValueDraft[]): PipelineKeyValueDraft[] {
  const kept = current.filter(param => param.key.trim() || param.value.trim())
  const names = new Set(kept.map(param => param.key.trim()))
  return [...kept, ...found.filter(param => !names.has(param.key))]
}
