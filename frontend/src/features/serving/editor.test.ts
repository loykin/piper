import { describe, expect, it } from 'vitest'
import { buildYAML, DEFAULT_FORM } from './editor'

describe('serving form YAML', () => {
  it('leaves unchosen identity fields empty instead of inventing example values', () => {
    const yaml = buildYAML(DEFAULT_FORM)
    expect(yaml).toContain('  name: ""')
    expect(yaml).toContain('      pipeline: ""')
    expect(yaml).toContain('      step: ""')
    expect(yaml).toContain('      artifact: ""')
    expect(yaml).not.toMatch(/my-model|my-pipeline|"train"|"model"/)
  })

  it('writes the chosen values', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, name: 'svc', pipeline: 'p', step: 's', artifact: 'a' })
    expect(yaml).toContain('  name: "svc"')
    expect(yaml).toContain('      step: "s"')
    expect(yaml).toContain('      artifact: "a"')
  })
})
