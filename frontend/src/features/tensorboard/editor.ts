// tensorboard feature — the start form's values and their YAML
import { appendEnvOptionsYaml, type EnvVarDraft } from '@/shared/env'
import { commandYaml, DEFAULT_RUNTIME_FIELDS, driverYaml, fromArtifactYaml, prepareYaml, type RunArtifactRef, type RuntimeFields } from '@/shared/workloadForm'

export interface FormState extends RunArtifactRef, RuntimeFields {
  name: string
  env: EnvVarDraft[]
  /** One shell command per line, run before the command. */
  prepare: string
  /** One argument per line. */
  command: string
}

/**
 * What the form starts with on an installation that owns `runtime`. The image has the
 * program; on the host it is installed into the server's own work directory. A container's own
 * localhost is not reachable from outside it, while on the host a server without
 * sign-in must not be open to the network.
 */
export function defaultForm(runtime: string): FormState {
  const onHost = runtime === 'baremetal'
  const host = onHost ? '127.0.0.1' : '0.0.0.0'
  return {
    ...DEFAULT_RUNTIME_FIELDS,
    name: '',
    env: [],
    pipeline: '',
    run: 'latest',
    step: '',
    artifact: '',
    image: 'tensorflow/tensorflow:2.18.0',
    prepare: onHost ? 'python3 -m venv .venv\n.venv/bin/python -m pip install -q --disable-pip-version-check tensorboard' : '',
    command: `${onHost ? '.venv/bin/tensorboard' : 'tensorboard'}\n--logdir=$PIPER_LOG_DIR\n--host=${host}\n--port=$PIPER_SERVICE_PORT`,
  }
}

/** The TensorBoard YAML for `f` on an installation that owns `runtime`. */
export function buildYAML(f: FormState, runtime: string): string {
  const optionsLines: string[] = []
  appendEnvOptionsYaml(optionsLines, '  ', f.env)
  return [
    'apiVersion: piper/v1',
    'kind: TensorBoard',
    'metadata:',
    `  name: ${JSON.stringify(f.name)}`,
    'spec:',
    ...optionsLines,
    '  logs:',
    ...fromArtifactYaml(f),
    '  run:',
    ...prepareYaml(f.prepare),
    ...commandYaml(f.command),
    ...driverYaml(f, runtime),
    '',
  ].join('\n')
}
