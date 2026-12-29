import { describe, expect, it } from 'vitest'
import { buildYAML, defaultForm, requirementsLine, serverTemplates } from './editor'

describe('serving form YAML', () => {
  it('leaves unchosen identity fields empty instead of inventing example values', () => {
    const yaml = buildYAML(defaultForm('baremetal'), 'baremetal')
    expect(yaml).toContain('  name: ""')
    expect(yaml).toContain('      pipeline: ""')
    expect(yaml).toContain('      step: ""')
    expect(yaml).toContain('      artifact: ""')
    expect(yaml).not.toMatch(/my-model|my-pipeline|"train"|"model"/)
  })

  it('writes the chosen values', () => {
    const yaml = buildYAML({ ...defaultForm('baremetal'), name: 'svc', pipeline: 'p', step: 's', artifact: 'a' }, 'baremetal')
    expect(yaml).toContain('  name: "svc"')
    expect(yaml).toContain('      step: "s"')
    expect(yaml).toContain('      artifact: "a"')
  })

  it('writes from_artifact for a pipeline artifact source', () => {
    const yaml = buildYAML({ ...defaultForm('baremetal'), name: 'svc', pipeline: 'p', step: 's', artifact: 'a', run: 'run-1' }, 'baremetal')
    expect(yaml).toContain('    from_artifact:\n      pipeline: "p"\n      step: "s"\n      artifact: "a"\n      run: "run-1"\n')
    expect(yaml).not.toContain('from_upload')
  })

  it('writes only from_upload for an upload source', () => {
    const yaml = buildYAML({ ...defaultForm('baremetal'), name: 'svc', modelSource: 'upload', upload: 'resnet50', pipeline: 'p', step: 's', artifact: 'a' }, 'baremetal')
    expect(yaml).toContain('  model:\n    from_upload: "resnet50"\n  run:')
    expect(yaml).not.toContain('from_artifact')
    expect(yaml).not.toContain('pipeline:')
  })

  it('derives k8s placement and settings from the owned runtime', () => {
    const yaml = buildYAML({ ...defaultForm('k8s'), image: 'img:1' }, 'k8s')
    expect(yaml).toContain('    placement:\n      runtime: k8s\n    k8s:\n      image: "img:1"')
    expect(yaml).not.toContain('docker:')
  })

  it('writes the docker image only on a docker installation', () => {
    const form = { ...defaultForm('docker'), image: 'img:2' }
    expect(buildYAML(form, 'docker')).toContain('    docker:\n      image: "img:2"')
    for (const runtime of ['docker', 'baremetal']) {
      const yaml = buildYAML(form, runtime)
      expect(yaml).not.toContain('placement:')
      expect(yaml).not.toContain('k8s:')
    }
    expect(buildYAML(form, 'baremetal')).not.toContain('docker:')
  })

  // Each line is one argument: "-m value" on a line reaches the server as a
  // single unknown word.
  it('writes template commands one argument per line, on the port of the form', () => {
    for (const [key, tpl] of Object.entries(serverTemplates('docker'))) {
      const args = tpl.command.split('\n')
      for (const arg of args) expect(arg, key).not.toMatch(/\s/)
      expect(tpl.command, key).toContain('$PIPER_MODEL_DIR')
      // A number here would be a second place that holds the port.
      expect(tpl.command, key).not.toMatch(/port=\d|:\d+$/m)
    }
  })

  // On the host the script runs with the Python of a .venv, which prepare makes; an
  // image has its own.
  it('starts Custom with the Python its prepare lines install into', () => {
    const host = defaultForm('baremetal')
    host.prepare += '\n\n' + requirementsLine('baremetal')
    expect(buildYAML(host, 'baremetal')).toContain([
      '  run:',
      '    prepare:',
      '      - ["sh", "-c", "python3 -m venv .venv"]',
      '      - ["sh", "-c", ".venv/bin/python -m pip install -q --disable-pip-version-check -r \\"$PIPER_MODEL_DIR/requirements.txt\\""]',
      '    command:',
      '      - ".venv/bin/python"',
      '      - "$PIPER_MODEL_DIR/serve.py"',
    ].join('\n'))
    for (const runtime of ['docker', 'k8s']) {
      expect(buildYAML(defaultForm(runtime), runtime)).toContain('  run:\n    command:\n      - "python3"\n')
      expect(requirementsLine(runtime)).toMatch(/^python3 -m pip/)
    }
  })

  it('writes a port only when one is given', () => {
    expect(buildYAML(defaultForm('baremetal'), 'baremetal')).not.toContain('port:')
    expect(buildYAML({ ...defaultForm('baremetal'), port: '9080' }, 'baremetal')).toContain('    port: 9080\n    health_path: "/"\n')
    // Its config file has the port, so nothing else can be chosen.
    for (const [key, tpl] of Object.entries(serverTemplates('docker'))) {
      expect(tpl.port, key).toBe(key === 'torchserve' ? '8080' : '')
    }
  })

  it('opens a server to the network only inside a container', () => {
    for (const runtime of ['docker', 'k8s']) {
      expect(serverTemplates(runtime).mlflow.command).toContain('--host=0.0.0.0')
    }
    for (const [key, tpl] of Object.entries(serverTemplates('baremetal'))) {
      expect(tpl.command, key).not.toContain('0.0.0.0')
    }
  })
})
