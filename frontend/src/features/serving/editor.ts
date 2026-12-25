// serving feature — YAML builder utilities
// Extracted from ServingPage
import { appendEnvOptionsYaml, type EnvVarDraft } from '@/shared/env'

export interface RuntimeTemplate {
  label: string
  description: string
  /** Offered only on a Kubernetes installation (true), only on a local one
   *  (false), or on both (undefined). */
  k8s?: boolean
  image: string
  imageOptions?: string[]
  command: string
  port: string
  healthPath: string
}

const CUSTOM_COMMAND = 'python3\n$PIPER_MODEL_DIR/serve.py'

export const RUNTIME_TEMPLATES: Record<string, RuntimeTemplate> = {
  custom: {
    label: 'Custom',
    description: 'A Python script in the model folder',
    image: '',
    command: CUSTOM_COMMAND,
    port: '8000',
    healthPath: '/',
  },
  triton: {
    label: 'Triton',
    description: 'NVIDIA Triton Inference Server (local)',
    k8s: false,
    image: '',
    command: 'tritonserver\n--model-repository=$PIPER_MODEL_DIR\n--http-port=8000',
    port: '8000',
    healthPath: '/v2/health/ready',
  },
  torchserve: {
    label: 'TorchServe',
    description: 'PyTorch model server (local)',
    k8s: false,
    image: '',
    command: 'torchserve\n--start\n--model-store=$PIPER_MODEL_DIR\n--foreground',
    port: '8080',
    healthPath: '/ping',
  },
  mlflow: {
    label: 'MLflow',
    description: 'MLflow built-in model server (local)',
    k8s: false,
    image: '',
    command: 'mlflow\nmodels\nserve\n-m $PIPER_MODEL_DIR\n--port=5000\n--no-conda',
    port: '5000',
    healthPath: '/health',
  },
  vllm: {
    label: 'vLLM',
    description: 'High-throughput LLM inference engine (local)',
    k8s: false,
    image: '',
    command: 'python\n-m vllm.entrypoints.openai.api_server\n--model=$PIPER_MODEL_DIR\n--port=8000',
    port: '8000',
    healthPath: '/health',
  },
  ollama: {
    label: 'Ollama',
    description: 'Local LLM runtime',
    k8s: false,
    image: '',
    command: 'ollama\nserve',
    port: '11434',
    healthPath: '/api/version',
  },
  triton_k8s: {
    label: 'Triton (k8s)',
    description: 'NVIDIA Triton on Kubernetes',
    k8s: true,
    image: 'nvcr.io/nvidia/tritonserver:24.12-py3',
    imageOptions: [
      'nvcr.io/nvidia/tritonserver:24.12-py3',
      'nvcr.io/nvidia/tritonserver:24.09-py3',
    ],
    command: 'tritonserver\n--model-repository=$PIPER_MODEL_DIR\n--http-port=8000',
    port: '8000',
    healthPath: '/v2/health/ready',
  },
  vllm_k8s: {
    label: 'vLLM (k8s)',
    description: 'vLLM inference engine on Kubernetes',
    k8s: true,
    image: 'vllm/vllm-openai:latest',
    imageOptions: ['vllm/vllm-openai:latest', 'vllm/vllm-openai:v0.6.6'],
    command: 'python\n-m vllm.entrypoints.openai.api_server\n--model=$PIPER_MODEL_DIR\n--port=8000',
    port: '8000',
    healthPath: '/health',
  },
  torchserve_k8s: {
    label: 'TorchServe (k8s)',
    description: 'PyTorch TorchServe on Kubernetes',
    k8s: true,
    image: 'pytorch/torchserve:latest-gpu',
    imageOptions: ['pytorch/torchserve:latest-gpu', 'pytorch/torchserve:latest'],
    command: 'torchserve\n--start\n--model-store=$PIPER_MODEL_DIR\n--foreground',
    port: '8080',
    healthPath: '/ping',
  },
  mlflow_k8s: {
    label: 'MLflow (k8s)',
    description: 'MLflow model server on Kubernetes',
    k8s: true,
    image: 'ghcr.io/mlflow/mlflow:v2.19.0',
    imageOptions: ['ghcr.io/mlflow/mlflow:v2.19.0', 'ghcr.io/mlflow/mlflow:latest'],
    command: 'mlflow\nmodels\nserve\n-m $PIPER_MODEL_DIR\n--port=5000\n--no-conda\n--host=0.0.0.0',
    port: '5000',
    healthPath: '/health',
  },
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
  k8sImage: string
  dockerImage: string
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
  k8sImage: '',
  dockerImage: '',
  command: CUSTOM_COMMAND,
  port: '8000',
  healthPath: '/',
  k8sNamespace: 'default',
  k8sReplicas: '1',
  k8sCPU: '',
  k8sMemory: '',
  k8sGPU: '',
  k8sImagePullPolicy: 'Always',
}

/** The templates offered on an installation that owns `runtime`. */
export function runtimeTemplates(runtime: string): [string, RuntimeTemplate][] {
  const isK8s = runtime === 'k8s'
  return Object.entries(RUNTIME_TEMPLATES).filter(([, tpl]) => tpl.k8s === undefined || tpl.k8s === isK8s)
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
      `      image: ${JSON.stringify(f.k8sImage)}`,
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
  } else if (runtime === 'docker' && f.dockerImage.trim()) {
    driverLines.push(`    docker:`, `      image: ${JSON.stringify(f.dockerImage)}`)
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
${cmdLines || '      - "python"\n      - "serve.py"'}
    port: ${f.port || '8000'}
    health_path: ${JSON.stringify(f.healthPath || '/')}
${driverLines.join('\n')}
`
}
