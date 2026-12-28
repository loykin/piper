import { describe, expect, it } from 'vitest'
import { appendEnvOptionsYaml, emptyEnvVarDraft, envVarProblem, envVarSchema } from './env'

const secret = { ...emptyEnvVarDraft(), name: 'TOKEN', source: 'credential' as const }

describe('envVarProblem', () => {
  it('names what a row still needs', () => {
    expect(envVarProblem(secret)).toBe('Environment variable TOKEN needs a credential.')
    expect(envVarProblem({ ...secret, credentialName: 'db' })).toBe('Environment variable TOKEN needs a key of credential db.')
    expect(envVarProblem({ ...emptyEnvVarDraft(), name: 'LEVEL' })).toBe('Environment variable LEVEL needs a value.')
    expect(envVarProblem({ ...emptyEnvVarDraft(), value: 'info' })).toBe('An environment variable needs a name.')
    expect(envVarSchema.safeParse({ ...secret, credentialName: 'db' }).success).toBe(false)
  })

  it('accepts a complete row, and an empty one, which is left out', () => {
    const rows = [emptyEnvVarDraft(), { ...secret, credentialName: 'db', credentialKey: 'password' }]
    expect(rows.map(envVarProblem)).toEqual(['', ''])
    const lines: string[] = []
    appendEnvOptionsYaml(lines, '', rows)
    expect(lines.filter(line => line.includes('- name:'))).toEqual(['    - name: "TOKEN"'])
  })
})
