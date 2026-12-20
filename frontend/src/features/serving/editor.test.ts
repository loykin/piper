import { describe, expect, it } from 'vitest'
import { buildYAML, DEFAULT_FORM, runtimeTemplates } from './editor'

describe('serving form YAML', () => {
  it('leaves unchosen identity fields empty instead of inventing example values', () => {
    const yaml = buildYAML(DEFAULT_FORM, 'baremetal')
    expect(yaml).toContain('  name: ""')
    expect(yaml).toContain('      pipeline: ""')
    expect(yaml).toContain('      step: ""')
    expect(yaml).toContain('      artifact: ""')
    expect(yaml).not.toMatch(/my-model|my-pipeline|"train"|"model"/)
  })

  it('writes the chosen values', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, name: 'svc', pipeline: 'p', step: 's', artifact: 'a' }, 'baremetal')
    expect(yaml).toContain('  name: "svc"')
    expect(yaml).toContain('      step: "s"')
    expect(yaml).toContain('      artifact: "a"')
  })

  it('writes from_artifact for a pipeline artifact source', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, name: 'svc', pipeline: 'p', step: 's', artifact: 'a', run: 'run-1' }, 'baremetal')
    expect(yaml).toContain('    from_artifact:\n      pipeline: "p"\n      step: "s"\n      artifact: "a"\n      run: "run-1"\n')
    expect(yaml).not.toContain('from_upload')
  })

  it('writes only from_upload for an upload source', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, name: 'svc', modelSource: 'upload', upload: 'resnet50', pipeline: 'p', step: 's', artifact: 'a' }, 'baremetal')
    expect(yaml).toContain('  model:\n    from_upload: "resnet50"\n  run:')
    expect(yaml).not.toContain('from_artifact')
    expect(yaml).not.toContain('pipeline:')
  })

  it('derives k8s placement and settings from the owned runtime', () => {
    const yaml = buildYAML({ ...DEFAULT_FORM, k8sImage: 'img:1', dockerImage: 'ignored' }, 'k8s')
    expect(yaml).toContain('    placement:\n      runtime: k8s\n    k8s:\n      image: "img:1"')
    expect(yaml).not.toContain('docker:')
  })

  it('writes the docker image only on a docker installation', () => {
    const form = { ...DEFAULT_FORM, dockerImage: 'img:2', k8sImage: 'ignored' }
    expect(buildYAML(form, 'docker')).toContain('    docker:\n      image: "img:2"')
    for (const runtime of ['docker', 'baremetal']) {
      const yaml = buildYAML(form, runtime)
      expect(yaml).not.toContain('placement:')
      expect(yaml).not.toContain('k8s:')
    }
    expect(buildYAML(form, 'baremetal')).not.toContain('docker:')
  })

  it('offers only the templates for the owned runtime', () => {
    const k8s = runtimeTemplates('k8s').map(([key]) => key)
    const local = runtimeTemplates('docker').map(([key]) => key)
    expect(k8s).toContain('custom')
    expect(k8s).toContain('triton_k8s')
    expect(k8s).not.toContain('triton')
    expect(local).toContain('custom')
    expect(local).toContain('triton')
    expect(local).not.toContain('triton_k8s')
  })
})
