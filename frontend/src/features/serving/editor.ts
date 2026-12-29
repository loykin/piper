// serving feature — YAML builder utilities
// Extracted from ServingPage
import { appendEnvOptionsYaml, type EnvVarDraft } from '@/shared/env'
import { commandYaml, DEFAULT_RUNTIME_FIELDS, driverYaml, fromArtifactYaml, prepareYaml, type RunArtifactRef, type RuntimeFields } from '@/shared/workloadForm'

export interface ServerTemplate {
  label: string
  description: string
  /** The container image on docker and k8s; the command runs on the host otherwise. */
  image: string
  /** One shell command per line, run before the command. */
  prepare: string
  /** One argument per line. */
  command: string
  /** Empty: Piper chooses, and the command reads it from $PIPER_SERVICE_PORT. */
  port: string
  healthPath: string
}

/** The templates for an installation that owns `runtime`. Each follows the
 *  server's own documentation and serves the model folder. They differ only in
 *  the address: a container's own localhost is not reachable from outside it,
 *  while on the host a server without sign-in must not be open to the network.
 *  Custom also differs in the Python: the image's, or a .venv in the service's own
 *  work directory. The programs of the others must be on the host. */
export function serverTemplates(runtime: string): Record<string, ServerTemplate> {
  const onHost = runtime === 'baremetal'
  const host = onHost ? '127.0.0.1' : '0.0.0.0'
  return {
    custom: {
      label: 'Custom',
      description: 'A Python script in the model folder',
      image: '',
      prepare: onHost ? 'python3 -m venv .venv' : '',
      command: `${onHost ? '.venv/bin/python' : 'python3'}\n$PIPER_MODEL_DIR/serve.py`,
      port: '',
      healthPath: '/',
    },
    triton: {
      label: 'Triton',
      description: 'NVIDIA Triton; the folder is a Triton model repository',
      image: 'nvcr.io/nvidia/tritonserver:24.12-py3',
      prepare: '',
      command: `tritonserver\n--model-repository=$PIPER_MODEL_DIR\n--http-address=${host}\n--http-port=$PIPER_SERVICE_PORT`,
      port: '',
      healthPath: '/v2/health/ready',
    },
    torchserve: {
      label: 'TorchServe',
      description: 'PyTorch TorchServe; the folder holds .mar files',
      image: 'pytorch/torchserve:latest',
      prepare: '',
      // Without --models it loads none; its own token check would refuse every
      // request that comes through Piper, which has checked the caller.
      // It takes its port only from a config file, so it stays on its own 8080.
      command: 'torchserve\n--start\n--foreground\n--model-store=$PIPER_MODEL_DIR\n--models=all\n--disable-token-auth',
      port: '8080',
      healthPath: '/ping',
    },
    mlflow: {
      label: 'MLflow',
      description: 'MLflow model server; the folder is a saved MLflow model (MLmodel)',
      image: 'ghcr.io/mlflow/mlflow:v2.19.0',
      prepare: '',
      command: `mlflow\nmodels\nserve\n--model-uri=$PIPER_MODEL_DIR\n--env-manager=local\n--host=${host}\n--port=$PIPER_SERVICE_PORT`,
      port: '',
      healthPath: '/health',
    },
    vllm: {
      label: 'vLLM',
      description: 'vLLM, OpenAI-compatible; the folder is a Hugging Face model',
      image: 'vllm/vllm-openai:latest',
      prepare: '',
      command: `vllm\nserve\n$PIPER_MODEL_DIR\n--host=${host}\n--port=$PIPER_SERVICE_PORT`,
      port: '',
      healthPath: '/health',
    },
  }
}

// Where the served model folder comes from: an artifact of a pipeline run
// (from_artifact) or an upload of this project (from_upload).
export type ModelSource = 'artifact' | 'upload'

export interface FormState extends RunArtifactRef, RuntimeFields {
  name: string
  env: EnvVarDraft[]
  modelSource: ModelSource
  upload: string
  templateKey: string
  prepare: string
  command: string
  port: string
  healthPath: string
  k8sReplicas: string
}

/** The form's fields that a template fills in. */
export function templateFields(runtime: string, templateKey: string) {
  const { image, prepare, command, port, healthPath } = serverTemplates(runtime)[templateKey]
  return { templateKey, image, prepare, command, port, healthPath }
}

/** What the form starts with on an installation that owns `runtime`. */
export function defaultForm(runtime: string): FormState {
  return {
    ...DEFAULT_RUNTIME_FIELDS,
    ...templateFields(runtime, 'custom'),
    name: '',
    env: [],
    modelSource: 'artifact',
    upload: '',
    pipeline: '',
    run: 'latest',
    step: '',
    artifact: '',
    k8sReplicas: '1',
  }
}

/** The prepare line that installs the packages the model's folder lists. pip's own
 *  notice of a new version would be the last line of the log, which a failure shows. */
export function requirementsLine(runtime: string): string {
  const python = runtime === 'baremetal' ? '.venv/bin/python' : 'python3'
  return `${python} -m pip install -q --disable-pip-version-check -r "$PIPER_MODEL_DIR/requirements.txt"`
}

/** The ModelService YAML for `f` on an installation that owns `runtime`. */
export function buildYAML(f: FormState, runtime: string): string {
  const optionsLines: string[] = []
  appendEnvOptionsYaml(optionsLines, '  ', f.env)
  return [
    'apiVersion: piper/v1',
    'kind: ModelService',
    'metadata:',
    `  name: ${JSON.stringify(f.name)}`,
    'spec:',
    ...optionsLines,
    '  model:',
    ...(f.modelSource === 'upload' ? [`    from_upload: ${JSON.stringify(f.upload)}`] : fromArtifactYaml(f)),
    '  run:',
    ...prepareYaml(f.prepare),
    ...commandYaml(f.command),
    ...(f.port ? [`    port: ${f.port}`] : []),
    `    health_path: ${JSON.stringify(f.healthPath || '/')}`,
    ...driverYaml(f, runtime, [`      replicas: ${f.k8sReplicas || '1'}`]),
    '',
  ].join('\n')
}
