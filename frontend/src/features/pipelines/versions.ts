import { parse as parseYAML } from 'yaml'
import type { PipelineTemplate } from './types'

/** The version to compare one that an agent saved with: the last a person saved before it.
 *  Another version of an agent is passed over, because nobody may have read that either. */
export function lastByPerson(versions: readonly PipelineTemplate[], version: PipelineTemplate): PipelineTemplate | undefined {
  return versions
    .filter(other => !other.client_id && other.name === version.name && other.id !== version.id && other.created_at < version.created_at)
    .sort((a, b) => b.created_at.localeCompare(a.created_at))[0]
}

export interface DiffLine { change: '' | '+' | '-', text: string }

/** `after` line by line, with the lines of `before` it no longer has. */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = before.trimEnd().split('\n'), b = after.trimEnd().split('\n')
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let end = 0
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++
  const x = a.slice(start, a.length - end), y = b.slice(start, b.length - end)
  const same = (lines: string[]): DiffLine[] => lines.map(text => ({ change: '', text }))
  const middle: DiffLine[] = []
  let i = 0, j = 0
  // Two long texts with nothing in common are not worth the table: one goes, one comes.
  if (x.length * y.length <= 4_000_000) {
    const common = Array.from({ length: x.length + 1 }, () => new Uint32Array(y.length + 1))
    for (let p = x.length - 1; p >= 0; p--) {
      for (let q = y.length - 1; q >= 0; q--) common[p][q] = x[p] === y[q] ? common[p + 1][q + 1] + 1 : Math.max(common[p + 1][q], common[p][q + 1])
    }
    while (i < x.length && j < y.length) {
      if (x[i] === y[j]) { middle.push({ change: '', text: x[i] }); i++; j++ }
      else if (common[i + 1][j] >= common[i][j + 1]) middle.push({ change: '-', text: x[i++] })
      else middle.push({ change: '+', text: y[j++] })
    }
  }
  while (i < x.length) middle.push({ change: '-', text: x[i++] })
  while (j < y.length) middle.push({ change: '+', text: y[j++] })
  return [...same(a.slice(0, start)), ...middle, ...same(a.slice(a.length - end))]
}

export interface RunChange { where: string, before?: string, after?: string }

/** What a version runs differently: commands, code, images, resources, and what a run's end
 *  starts. Everything it runs without a `before`; undefined when a YAML cannot be read. */
export function runChanges(before: string | undefined, after: string): RunChange[] | undefined {
  try {
    const old = before === undefined ? new Map<string, string>() : executed(before)
    const now = executed(after)
    return [...new Set([...now.keys(), ...old.keys()])]
      .filter(where => old.get(where) !== now.get(where))
      .map(where => ({ where, before: old.get(where), after: now.get(where) }))
  } catch {
    return undefined
  }
}

/** Fields of a step that decide its data, not what is executed. */
const DATA = new Set(['name', 'params', 'inputs', 'outputs', 'depends_on'])

function executed(yaml: string): Map<string, string> {
  const found = new Map<string, string>()
  const add = (where: string, value: unknown) => {
    if (value === null || value === undefined) return
    if (typeof value === 'object' && !Array.isArray(value)) {
      for (const [key, inner] of Object.entries(value)) add(`${where}.${key}`, inner)
    } else {
      found.set(where, typeof value === 'string' ? value : JSON.stringify(value))
    }
  }
  const document = parseYAML(yaml, { stringKeys: true }) as { spec?: Record<string, unknown> & { steps?: Record<string, unknown>[] } } | null
  const { steps = [], parameters: _parameters, metrics: _metrics, ...rest } = document?.spec ?? {}
  for (const step of steps) {
    for (const [key, value] of Object.entries(step)) if (!DATA.has(key)) add(`${String(step.name)}: ${key}`, value)
  }
  for (const [key, value] of Object.entries(rest)) add(key, value)
  return found
}
