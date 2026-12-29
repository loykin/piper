// serving feature — YAML builder utilities
// Extracted from ServingPage
import { appendEnvOptionsYaml, type EnvVarDraft } from '@/shared/env'
import { commandYaml, DEFAULT_RUNTIME_FIELDS, driverYaml, fromArtifactYaml, type RunArtifactRef, type RuntimeFields } from '@/shared/workloadForm'

export interface ServerTemplate {
  label: string
  description: string
  /** The container image on docker and k8s; the command runs on the host otherwise. */
  image: string
  /** One argument per line. */
  command: string
  /** Empty: Piper chooses, and the command reads it from $PIPER_SERVICE_PORT. */
  port: string
  healthPath: string
}

const CUSTOM: ServerTemplate = {
  label: 'Custom',
  description: 'A Python script in the model folder',
  image: '',
  command: 'python3\n$PIPER_MODEL_DIR/serve.py',
  port: '',
  healthPath: '/',
}

/** The templates for an installation that owns `runtime`. Each follows the
 *  server's own documentation and serves the model folder. They differ only in
 *  the address: a container's own localhost is not reachable from outside it,
 *  while on the host a server without sign-in must not be open to the network. */
export function serverTemplates(runtime: string): Record<string, ServerTemplate> {
  const host = runtime === 'baremetal' ? '127.0.0.1' : '0.0.0.0'
  return {
    custom: CUSTOM,
    triton: {
      label: 'Triton',
      description: 'NVIDIA Triton; the folder is a Triton model repository',
      image: 'nvcr.io/nvidia/tritonserver:24.12-py3',
      command: `tritonserver\n--model-repository=$PIPER_MODEL_DIR\n--http-address=${host}\n--http-port=$PIPER_SERVICE_PORT`,
      port: '',
      healthPath: '/v2/health/ready',
    },
    torchserve: {
      label: 'TorchServe',
      description: 'PyTorch TorchServe; the folder holds .mar files',
      image: 'pytorch/torchserve:latest',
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
      command: `mlflow\nmodels\nserve\n--model-uri=$PIPER_MODEL_DIR\n--env-manager=local\n--host=${host}\n--port=$PIPER_SERVICE_PORT`,
      port: '',
      healthPath: '/health',
    },
    vllm: {
      label: 'vLLM',
      description: 'vLLM, OpenAI-compatible; the folder is a Hugging Face model',
      image: 'vllm/vllm-openai:latest',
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
  command: string
  port: string
  healthPath: string
  k8sReplicas: string
}

export const DEFAULT_FORM: FormState = {
  ...DEFAULT_RUNTIME_FIELDS,
  name: '',
  env: [],
  modelSource: 'artifact',
  upload: '',
  pipeline: '',
  run: 'latest',
  step: '',
  artifact: '',
  templateKey: 'custom',
  image: CUSTOM.image,
  command: CUSTOM.command,
  port: CUSTOM.port,
  healthPath: CUSTOM.healthPath,
  k8sReplicas: '1',
}

/** The form's fields that a template fills in, or none for an unknown key. */
export function templateFields(runtime: string, templateKey: string): Partial<FormState> {
  const template = serverTemplates(runtime)[templateKey]
  if (!template) return {}
  const { image, command, port, healthPath } = template
  return { templateKey, image, command, port, healthPath }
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
    ...commandYaml(f.command),
    ...(f.port ? [`    port: ${f.port}`] : []),
    `    health_path: ${JSON.stringify(f.healthPath || '/')}`,
    ...driverYaml(f, runtime, [`      replicas: ${f.k8sReplicas || '1'}`]),
    '',
  ].join('\n')
}
