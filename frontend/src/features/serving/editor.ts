// serving feature — YAML builder utilities
// Extracted from ServingPage
import { appendEnvOptionsYaml, type EnvVarDraft } from '@/shared/env'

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
    tensorboard: {
      label: 'TensorBoard',
      description: 'TensorBoard; the folder holds event files. Open shows it',
      image: 'tensorflow/tensorflow:2.18.0',
      command: `tensorboard\n--logdir=$PIPER_MODEL_DIR\n--host=${host}\n--port=$PIPER_SERVICE_PORT`,
      port: '',
      healthPath: '/',
    },
  }
}

// Where the served model folder comes from: an artifact of a pipeline run
// (from_artifact) or an upload of this project (from_upload).
export type ModelSource = 'artifact' | 'upload'

export interface FormState {
  name: string
  env: EnvVarDraft[]
  modelSource: ModelSource
  upload: string
  pipeline: string
  run: string
  step: string
  artifact: string
  templateKey: string
  /** The container image, on docker and k8s. */
  image: string
  command: string
  port: string
  healthPath: string
  k8sNamespace: string
  k8sReplicas: string
  k8sCPU: string
  k8sMemory: string
  k8sGPU: string
  k8sImagePullPolicy: string
}

export const DEFAULT_FORM: FormState = {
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
  k8sNamespace: 'default',
  k8sReplicas: '1',
  k8sCPU: '',
  k8sMemory: '',
  k8sGPU: '',
  k8sImagePullPolicy: 'Always',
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
  const cmdLines = f.command.split('\n').filter(Boolean).map(c => `      - ${JSON.stringify(c)}`).join('\n')
  const isK8s = runtime === 'k8s'
  const optionsLines: string[] = []
  appendEnvOptionsYaml(optionsLines, '  ', f.env)

  // driver block
  const driverLines: string[] = [`  driver:`]

  // placement — local (baremetal/docker) deploys leave placement.runtime
  // empty; this Piper installation owns exactly one runtime, so there is
  // nothing to route explicitly.
  if (isK8s) {
    driverLines.push(`    placement:`, `      runtime: k8s`)
  }

  // k8s-specific settings
  const hasResources = f.k8sCPU || f.k8sMemory || f.k8sGPU
  if (isK8s) {
    driverLines.push(
      `    k8s:`,
      `      image: ${JSON.stringify(f.image)}`,
      `      namespace: ${JSON.stringify(f.k8sNamespace || 'default')}`,
      `      replicas: ${f.k8sReplicas || '1'}`,
      `      image_pull_policy: ${JSON.stringify(f.k8sImagePullPolicy || 'Always')}`,
    )
    if (hasResources) {
      driverLines.push(`      resources:`)
      if (f.k8sCPU)    driverLines.push(`        cpu: ${JSON.stringify(f.k8sCPU)}`)
      if (f.k8sMemory) driverLines.push(`        memory: ${JSON.stringify(f.k8sMemory)}`)
      if (f.k8sGPU)    driverLines.push(`        gpu: ${JSON.stringify(f.k8sGPU)}`)
    }
  } else if (runtime === 'docker' && f.image.trim()) {
    driverLines.push(`    docker:`, `      image: ${JSON.stringify(f.image)}`)
  }

  const modelLines = f.modelSource === 'upload'
    ? [`    from_upload: ${JSON.stringify(f.upload)}`]
    : [
        `    from_artifact:`,
        `      pipeline: ${JSON.stringify(f.pipeline)}`,
        `      step: ${JSON.stringify(f.step)}`,
        `      artifact: ${JSON.stringify(f.artifact)}`,
        `      run: ${JSON.stringify(f.run || 'latest')}`,
      ]

  return `apiVersion: piper/v1
kind: ModelService
metadata:
  name: ${JSON.stringify(f.name)}
spec:
${optionsLines.length ? `${optionsLines.join('\n')}\n` : ''}
  model:
${modelLines.join('\n')}
  run:
    command:
${cmdLines}
${f.port ? `    port: ${f.port}\n` : ''}    health_path: ${JSON.stringify(f.healthPath || '/')}
${driverLines.join('\n')}
`
}
