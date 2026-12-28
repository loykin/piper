import { z } from 'zod'

export type EnvVarSourceMode = 'value' | 'credential'

export interface EnvVarDraft {
  name: string
  value: string
  source: EnvVarSourceMode
  credentialName: string
  credentialKey: string
}

export function emptyEnvVarDraft(): EnvVarDraft {
  return { name: '', value: '', source: 'value', credentialName: '', credentialKey: '' }
}

export function envVarDraftFromYamlEntry(value: unknown): EnvVarDraft {
  const entry = (value ?? {}) as Record<string, unknown>
  const valueFrom = (entry.valueFrom ?? {}) as Record<string, unknown>
  const credentialRef = (valueFrom.credentialRef ?? {}) as Record<string, unknown>
  const credentialName = String(credentialRef.name ?? '')
  const credentialKey = String(credentialRef.key ?? '')
  if (credentialName || credentialKey) {
    return {
      name: String(entry.name ?? ''),
      value: '',
      source: 'credential',
      credentialName,
      credentialKey,
    }
  }
  return {
    name: String(entry.name ?? ''),
    value: String(entry.value ?? ''),
    source: 'value',
    credentialName: '',
    credentialKey: '',
  }
}

/** A row nobody filled in, which is left out. */
function isBlank(item: EnvVarDraft): boolean {
  return !item.name.trim() && !item.value && !item.credentialName && !item.credentialKey
}

/** What a row still needs, or '' when it can be submitted. */
export function envVarProblem(item: EnvVarDraft): string {
  if (isBlank(item)) return ''
  const name = item.name.trim()
  if (!name) return 'An environment variable needs a name.'
  if (item.source === 'value') return item.value ? '' : `Environment variable ${name} needs a value.`
  if (!item.credentialName) return `Environment variable ${name} needs a credential.`
  return item.credentialKey ? '' : `Environment variable ${name} needs a key of credential ${item.credentialName}.`
}

export const envVarSchema = z.object({
  name: z.string(),
  value: z.string(),
  source: z.enum(['value', 'credential']),
  credentialName: z.string(),
  credentialKey: z.string(),
}).superRefine((item, context) => {
  const message = envVarProblem(item)
  if (message) context.addIssue({ code: 'custom', path: ['name'], message })
})

/** Writes every row somebody began, finished or not: a row left out here would be gone without a word. */
export function appendEnvOptionsYaml(lines: string[], indent: string, env: EnvVarDraft[]) {
  const items = env.filter(item => !isBlank(item))
  if (items.length === 0) return
  lines.push(`${indent}options:`, `${indent}  env:`)
  for (const item of items) {
    lines.push(`${indent}    - name: ${JSON.stringify(item.name.trim())}`)
    if (item.source === 'credential') {
      lines.push(
        `${indent}      valueFrom:`,
        `${indent}        credentialRef:`,
        `${indent}          name: ${JSON.stringify(item.credentialName.trim())}`,
        `${indent}          key: ${JSON.stringify(item.credentialKey.trim())}`,
      )
    } else {
      lines.push(`${indent}      value: ${JSON.stringify(item.value)}`)
    }
  }
}
