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

  it('writes from_artifact for a pipeline artifact source', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, name: 'svc', pipeline: 'p', step: 's', artifact: 'a', run: 'run-1' })
    expect(yaml).toContain('    from_artifact:\n      pipeline: "p"\n      step: "s"\n      artifact: "a"\n      run: "run-1"\n')
    expect(yaml).not.toContain('from_upload')
  })

  it('writes only from_upload for an upload source', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, name: 'svc', modelSource: 'upload', upload: 'resnet50', pipeline: 'p', step: 's', artifact: 'a' })
    expect(yaml).toContain('  model:\n    from_upload: "resnet50"\n  run:')
    expect(yaml).not.toContain('from_artifact')
    expect(yaml).not.toContain('pipeline:')
  })
})
