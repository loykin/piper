import { describe, expect, it } from 'vitest'
import { buildK8sYAML, buildWorkerYAML, DEFAULT_K8S, DEFAULT_WORKER } from './editor'

describe('notebook form YAML', () => {
  it('writes prepare steps without naming a runtime', () => {
    const yamls = [
      buildK8sYAML({ ...DEFAULT_K8S, prepare: 'pip install x' }),
      buildWorkerYAML({ ...DEFAULT_WORKER, prepare: 'pip install x' }, 'docker'),
      buildWorkerYAML({ ...DEFAULT_WORKER, prepare: 'pip install x' }, 'baremetal'),
    ]
    for (const yaml of yamls) {
      expect(yaml).toContain('  prepare:\n    steps:\n      - type: command\n        command: ["sh", "-lc", "pip install x"]\n')
      expect(yaml).not.toContain('backend:')
    }
  })

  it('places the notebook on the given worker runtime', () => {
    expect(buildWorkerYAML(DEFAULT_WORKER, 'docker')).toContain('      runtime: docker\n    docker:\n')
    const baremetal = buildWorkerYAML({ ...DEFAULT_WORKER, gpus: '0' }, 'baremetal')
    expect(baremetal).toContain('      runtime: baremetal\n    process:\n      gpus: "0"\n')
    expect(baremetal).not.toContain('docker:')
  })
})
