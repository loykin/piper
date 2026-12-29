import { z } from 'zod'

// What the forms of the servers that run over a stored folder (a model service,
// a TensorBoard) have in common: the fields of the owned runtime, and the YAML of
// the blocks both kinds share. Each form owns its own kind and the rest of it.

/** The container image and Kubernetes settings of a workload. */
export interface RuntimeFields {
  /** The container image, on docker and k8s. */
  image: string
  k8sNamespace: string
  k8sCPU: string
  k8sMemory: string
  k8sGPU: string
  k8sImagePullPolicy: string
}

export const DEFAULT_RUNTIME_FIELDS: RuntimeFields = {
  image: '',
  k8sNamespace: 'default',
  k8sCPU: '',
  k8sMemory: '',
  k8sGPU: '',
  k8sImagePullPolicy: 'Always',
}

export const runtimeFieldsShape = {
  image: z.string(),
  k8sNamespace: z.string(),
  k8sCPU: z.string(),
  k8sMemory: z.string(),
  k8sGPU: z.string(),
  k8sImagePullPolicy: z.string(),
}

/** What the image field still needs on `runtime`, or ''. */
export function imageProblem(image: string, runtime: string): string {
  return runtime !== 'baremetal' && !image.trim() ? 'Container image is required.' : ''
}

/** An artifact of a pipeline run; `run` is a run's id or "latest". */
export interface RunArtifactRef {
  pipeline: string
  run: string
  step: string
  artifact: string
}

export function fromArtifactYaml(ref: RunArtifactRef): string[] {
  return [
    `    from_artifact:`,
    `      pipeline: ${JSON.stringify(ref.pipeline)}`,
    `      step: ${JSON.stringify(ref.step)}`,
    `      artifact: ${JSON.stringify(ref.artifact)}`,
    `      run: ${JSON.stringify(ref.run || 'latest')}`,
  ]
}

/** `command` has one argument per line. */
export function commandYaml(command: string): string[] {
  return ['    command:', ...command.split('\n').filter(Boolean).map(arg => `      - ${JSON.stringify(arg)}`)]
}

/** `prepare` has one shell command per line, run before the command. */
export function prepareYaml(prepare: string): string[] {
  const lines = prepare.split('\n').map(line => line.trim()).filter(Boolean)
  if (lines.length === 0) return []
  return ['    prepare:', ...lines.map(line => `      - ["sh", "-c", ${JSON.stringify(line)}]`)]
}

/** The driver block; `k8sLines` are the lines of `k8s:` only one kind has. */
export function driverYaml(f: RuntimeFields, runtime: string, k8sLines: string[] = []): string[] {
  const lines = ['  driver:']
  if (runtime === 'k8s') {
    lines.push(
      `    placement:`,
      `      runtime: k8s`,
      `    k8s:`,
      `      image: ${JSON.stringify(f.image)}`,
      `      namespace: ${JSON.stringify(f.k8sNamespace || 'default')}`,
      ...k8sLines,
      `      image_pull_policy: ${JSON.stringify(f.k8sImagePullPolicy || 'Always')}`,
    )
    if (f.k8sCPU || f.k8sMemory || f.k8sGPU) lines.push(`      resources:`)
    if (f.k8sCPU) lines.push(`        cpu: ${JSON.stringify(f.k8sCPU)}`)
    if (f.k8sMemory) lines.push(`        memory: ${JSON.stringify(f.k8sMemory)}`)
    if (f.k8sGPU) lines.push(`        gpu: ${JSON.stringify(f.k8sGPU)}`)
  } else if (runtime === 'docker' && f.image.trim()) {
    // The installation owns one runtime, so there is no placement to write.
    lines.push(`    docker:`, `      image: ${JSON.stringify(f.image)}`)
  }
  return lines
}
