import { describe, expect, it } from 'vitest'
import { buildYAML, defaultForm } from './editor'

const picked = { name: 'tb', pipeline: 'p', run: 'run-1', step: 's', artifact: 'a' }

describe('tensorboard form YAML', () => {
  it('writes the chosen logs and the command, one argument per line', () => {
    const yaml = buildYAML({ ...defaultForm('docker'), ...picked }, 'docker')
    expect(yaml).toContain('kind: TensorBoard\nmetadata:\n  name: "tb"\nspec:\n  logs:\n    from_artifact:\n      pipeline: "p"\n      step: "s"\n      artifact: "a"\n      run: "run-1"\n  run:\n    command:\n      - "tensorboard"\n      - "--logdir=$PIPER_LOG_DIR"\n')
    expect(yaml).toContain('  driver:\n    docker:\n      image: "tensorflow/tensorflow:')
    expect(yaml).not.toMatch(/model|MODEL|health_path|replicas/)
  })

  it('writes the fields of the owned runtime', () => {
    const k8s = buildYAML({ ...defaultForm('k8s'), ...picked, k8sNamespace: 'ns', k8sMemory: '1Gi' }, 'k8s')
    expect(k8s).toContain('      namespace: "ns"\n      image_pull_policy: "Always"\n      resources:\n        memory: "1Gi"\n')
    expect(buildYAML({ ...defaultForm('baremetal'), ...picked }, 'baremetal')).not.toContain('image')
  })

  it('installs the program on the host, where no image has it', () => {
    expect(buildYAML({ ...defaultForm('baremetal'), ...picked }, 'baremetal')).toContain('  run:\n    prepare:\n      - ["sh", "-c", "python3 -m venv .venv"]\n      - ["sh", "-c", ".venv/bin/python -m pip install -q --disable-pip-version-check tensorboard"]\n    command:\n      - ".venv/bin/tensorboard"\n')
  })

  it('opens it to the network only inside a container', () => {
    for (const runtime of ['docker', 'k8s']) expect(defaultForm(runtime).command).toContain('--host=0.0.0.0')
    expect(defaultForm('baremetal').command).toContain('--host=127.0.0.1')
  })
})
