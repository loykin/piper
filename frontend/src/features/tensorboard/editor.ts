// tensorboard feature — the start form's values and their YAML
import { appendEnvOptionsYaml, type EnvVarDraft } from '@/shared/env'
import { commandYaml, DEFAULT_RUNTIME_FIELDS, driverYaml, fromArtifactYaml, type RunArtifactRef, type RuntimeFields } from '@/shared/workloadForm'

export interface FormState extends RunArtifactRef, RuntimeFields {
  name: string
  env: EnvVarDraft[]
  /** One argument per line. */
  command: string
}

/**
 * What the form starts with on an installation that owns `runtime`. A container's own
 * localhost is not reachable from outside it, while on the host a server without
 * sign-in must not be open to the network.
 */
export function defaultForm(runtime: string): FormState {
  const host = runtime === 'baremetal' ? '127.0.0.1' : '0.0.0.0'
  return {
    ...DEFAULT_RUNTIME_FIELDS,
    name: '',
    env: [],
    pipeline: '',
    run: 'latest',
    step: '',
    artifact: '',
    image: 'tensorflow/tensorflow:2.18.0',
    command: `tensorboard\n--logdir=$PIPER_LOG_DIR\n--host=${host}\n--port=$PIPER_SERVICE_PORT`,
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
    ...commandYaml(f.command),
    ...driverYaml(f, runtime),
    '',
  ].join('\n')
}
