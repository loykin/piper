import { describe, expect, it } from 'vitest'
import { schedulePipelineYaml } from './source'

describe('schedulePipelineYaml', () => {
  it('uses the raw YAML of a raw schedule', () => {
    expect(schedulePipelineYaml({ pipeline_yaml: 'raw: 1' }, 'ignored')).toBe('raw: 1')
  })
  it('uses the version YAML of a template schedule, which holds none of its own', () => {
    expect(schedulePipelineYaml({ pipeline_yaml: '', template_version_id: 'v1' }, 'version: 1')).toBe('version: 1')
    expect(schedulePipelineYaml({ pipeline_yaml: '', template_version_id: 'v1' }, undefined)).toBe('')
  })
  it('is empty before the schedule loads', () => {
    expect(schedulePipelineYaml(undefined, 'x')).toBe('')
  })
})
