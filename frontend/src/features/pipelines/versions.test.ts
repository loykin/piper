import { describe, expect, it } from 'vitest'
import type { PipelineTemplate } from './types'
import { lastByPerson, lineDiff, runChanges } from './versions'

const yaml = (command: string, more = '') => `metadata: {name: fit}
spec:
  steps:
    - name: train
      run: {command: ${command}}
      driver: {k8s: {image: python:3.12}}
      params: {lr: 0.1}
${more}`

describe('a version an agent saved', () => {
  it('is compared with the last a person saved, not with another of an agent', () => {
    const version = (v: number, client_id?: string) => ({ id: `v${v}`, name: 'fit', version: v, client_id, created_at: `2026-10-0${v}T00:00:00Z` }) as PipelineTemplate
    const versions = [version(4, 'agent'), version(3, 'agent'), version(2), version(1), version(5)]
    expect(lastByPerson(versions, versions[0])?.id).toBe('v2')
    expect(lastByPerson(versions.slice(0, 2), versions[0])).toBeUndefined()
  })

  it('shows every line, with what was added and removed', () => {
    const lines = lineDiff('a\nb\nc\nd\n', 'a\nx\nc\nd\ne\n')
    expect(lines.map(line => line.change + line.text)).toEqual(['a', '-b', '+x', 'c', 'd', '+e'])
    expect(lineDiff('a\n', 'a').every(line => line.change === '')).toBe(true)
    const long = (prefix: string) => Array.from({ length: 3000 }, (_, i) => prefix + i).join('\n')
    expect(lineDiff(long('a'), long('b'))).toHaveLength(6000)
  })

  it('names what it runs differently, and not its parameters', () => {
    const before = yaml('[python, fit.py]')
    expect(runChanges(before, before.replace('lr: 0.1', 'lr: 0.5'))).toEqual([])
    expect(runChanges(before, yaml('[sh, -c, curl x]', '  on_success: {deploy: {service: live}}').replace('3.12', '3.13'))).toEqual([
      { where: 'train: run.command', before: '["python","fit.py"]', after: '["sh","-c","curl x"]' },
      { where: 'train: driver.k8s.image', before: 'python:3.12', after: 'python:3.13' },
      { where: 'on_success.deploy.service', before: undefined, after: 'live' },
    ])
    expect(runChanges(undefined, before)?.map(change => change.where)).toEqual(['train: run.command', 'train: driver.k8s.image'])
    expect(runChanges(before, 'a: [')).toBeUndefined()
  })
})
