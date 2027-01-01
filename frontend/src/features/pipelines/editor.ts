import { stringify as stringifyYAML } from 'yaml'
import { parseExactYAML } from '@/lib/exactNumbers'
import {
  appendEnvOptionsYaml,
  envVarDraftFromYamlEntry,
  envVarProblem,
  type EnvVarDraft,
} from '@/shared/env'

export type PipelineTaskType = 'command' | 'python' | 'notebook'

/** The drag data type of a task dragged from the palette; only the canvas reads it. */
export const STEP_DRAG_TYPE = 'application/x-piper-step'

/** An output of an earlier task, as `task/output`. */
export interface PipelineInputDraft {
  name: string
  from: string
}

/** A file or folder the task keeps, relative to its $PIPER_OUTPUT_DIR. */
export interface PipelineOutputDraft {
  name: string
  path: string
}

export interface PipelineKeyValueDraft {
  key: string
  value: string
}

export interface PipelineDriverDraft {
  placementRuntime: string
  k8sImage: string
  k8sNamespace: string
  k8sReplicas: string
  k8sImagePullPolicy: string
  dockerImage: string
  dockerCPUs: string
  dockerMemLimit: string
  dockerShmSize: string
  processEnv: string
  processGPUs: string
}

export interface PipelineDefaultsDraft extends PipelineDriverDraft {
  cpu: string
  memory: string
  gpu: string
}

export interface PipelineStepDraft {
  id: string
  name: string
  // Editor-only: which palette template the task came from. Not written to
  // YAML — reopening derives it from the path extension (taskTypeFromPath).
  type: PipelineTaskType
  sourcePath: string
  // One shell command per line; each line is written as [sh, -c, line].
  prepare: string[]
  // run.reuse_prepare: the prepare lines make $PIPER_PREPARED_DIR, which a
  // later run of the same lines and files uses again.
  reusePrepare: boolean
  deps: string[]
  dependsOn: string[]
  // run.command as the YAML has it; the form shows it through commandText.
  command: string[]
  inputs: PipelineInputDraft[]
  outputs: PipelineOutputDraft[]
  params: PipelineKeyValueDraft[]
  env: EnvVarDraft[]
  cpu: string
  memory: string
  gpu: string
  driver: PipelineDriverDraft
}

export interface PipelineSourceDraft {
  type: 'git'
  repo: string
  branch: string
  credentialRef: string
}

export interface PipelineDraft {
  name: string
  steps: PipelineStepDraft[]
  source?: PipelineSourceDraft
  defaults: PipelineDefaultsDraft
  /** spec.parameters as the YAML has it: Design keeps the declarations, and YAML edits them. */
  parameters?: Record<string, unknown>
  /** spec.metrics, kept in the same way. */
  metrics?: unknown[]
}

/** The argv that runs what the Command field holds; -e stops it at the first line that fails. */
export function shellCommand(text: string): string[] {
  return text.trim() ? ['sh', '-ec', text] : []
}

/** An argv as the shell text that runs the same: the script of sh -c, or else its quoted arguments. */
export function commandText(argv: string[]): string {
  if (argv.length === 3 && argv[0] === 'sh' && (argv[1] === '-c' || argv[1] === '-ec')) return argv[2]
  return argv.map(arg => /^[\w@%+=:,./-]+$/.test(arg) ? arg : `'${arg.replaceAll("'", `'\\''`)}'`).join(' ')
}

let nextStepSeq = 0

function nextStepId(): string {
  nextStepSeq += 1
  return `task-${nextStepSeq}`
}

function nextStepName(index = 0): string {
  return `task-${index + 1}`
}

function defaultParams(): PipelineKeyValueDraft[] {
  return []
}

function defaultEnv(): EnvVarDraft[] {
  return []
}

export function defaultPipelineDriver(): PipelineDriverDraft {
  return {
    placementRuntime: '',
    k8sImage: '',
    k8sNamespace: '',
    k8sReplicas: '',
    k8sImagePullPolicy: '',
    dockerImage: '',
    dockerCPUs: '',
    dockerMemLimit: '',
    dockerShmSize: '',
    processEnv: '',
    processGPUs: '',
  }
}

export function defaultPipelineDefaults(): PipelineDefaultsDraft {
  return { ...defaultPipelineDriver(), cpu: '', memory: '', gpu: '' }
}

export function defaultPipelineStep(index = 0, type: PipelineTaskType = 'command'): PipelineStepDraft {
  const name = nextStepName(index)
  return {
    id: nextStepId(),
    name,
    type,
    sourcePath: '',
    prepare: [],
    reusePrepare: false,
    deps: [],
    dependsOn: index > 0 ? [nextStepName(index - 1)] : [],
    command: [],
    inputs: [],
    outputs: [],
    params: defaultParams(),
    env: defaultEnv(),
    cpu: '',
    memory: '',
    gpu: '',
    driver: defaultPipelineDriver(),
  }
}

export function defaultPipelineDraft(): PipelineDraft {
  return { name: 'my-pipeline', steps: [], defaults: defaultPipelineDefaults() }
}

function stringValue(value: unknown): string {
  return value == null ? '' : String(value)
}

function parseDriver(value: unknown): PipelineDefaultsDraft {
  const driver = (value ?? {}) as Record<string, unknown>
  const placement = (driver.placement ?? {}) as Record<string, unknown>
  const k8s = (driver.k8s ?? {}) as Record<string, unknown>
  const resources = (k8s.resources ?? {}) as Record<string, unknown>
  const docker = (driver.docker ?? {}) as Record<string, unknown>
  const process = (driver.process ?? {}) as Record<string, unknown>
  return {
    placementRuntime: stringValue(placement.runtime),
    k8sImage: stringValue(k8s.image),
    k8sNamespace: stringValue(k8s.namespace),
    k8sReplicas: stringValue(k8s.replicas),
    k8sImagePullPolicy: stringValue(k8s.image_pull_policy),
    dockerImage: stringValue(docker.image),
    dockerCPUs: stringValue(docker.cpus),
    dockerMemLimit: stringValue(docker.mem_limit),
    dockerShmSize: stringValue(docker.shm_size),
    processEnv: stringValue(process.env),
    processGPUs: stringValue(process.gpus),
    cpu: stringValue(resources.cpu),
    memory: stringValue(resources.memory),
    gpu: stringValue(resources.gpu),
  }
}

/** The container image a task of the pipeline runs in; '' without one, or when the YAML does not parse. */
export function taskImage(yaml: string, task: string): string {
  try {
    const { steps, defaults } = parsePipelineDraftYaml(yaml)
    const driver = steps.find(step => step.name === task)?.driver
    return driver?.dockerImage || driver?.k8sImage || defaults.dockerImage || defaults.k8sImage
  } catch {
    return ''
  }
}

/** The palette kind a task's entry file implies; only the editor uses it. */
export function taskTypeFromPath(path: string): PipelineTaskType {
  if (path.endsWith('.ipynb')) return 'notebook'
  if (path.endsWith('.py')) return 'python'
  return 'command'
}

// [sh, -c, line] is how the editor writes a prepare line; any other argv is
// shown space-joined, and the Design-loss check flags it if that changes it.
function prepareLineFromYaml(value: unknown): string {
  const argv = Array.isArray(value) ? value.map(String) : [String(value ?? '')]
  return argv.length === 3 && argv[0] === 'sh' && argv[1] === '-c' ? argv[2] : argv.join(' ')
}

export function parsePipelineDraftYaml(yaml: string): PipelineDraft {
  const document = parseExactYAML(yaml || '', { stringKeys: true }) as {
    metadata?: { name?: unknown }
    spec?: { defaults?: { driver?: unknown }, parameters?: Record<string, unknown> | null, metrics?: unknown[] | null, steps?: unknown[] }
  } | null
  const rawSteps = Array.isArray(document?.spec?.steps) ? document.spec.steps : []
  const steps = rawSteps.map((value, index) => {
    const step = value as Record<string, unknown>
    const run = (step.run ?? {}) as Record<string, unknown>
    const type = taskTypeFromPath(String(run.path ?? ''))
    const stepLabel = String(step.name ?? nextStepName(index))
    const artifacts = (key: 'inputs' | 'outputs'): Record<string, unknown>[] => {
      const values = Array.isArray(step[key]) ? step[key] : []
      return values.map((value, artifactIndex) => {
        if (value === null || typeof value !== 'object' || Array.isArray(value)) {
          throw new Error(
            `Step "${stepLabel}": ${key}[${artifactIndex}] must be an artifact object ({ name, ${key === 'inputs' ? 'from' : 'path'} }), not a bare value like ${JSON.stringify(value)}.`,
          )
        }
        return value as Record<string, unknown>
      })
    }
    const paramsObject = (step.params ?? {}) as Record<string, unknown>
    const options = (step.options ?? {}) as Record<string, unknown>
    const envValues = Array.isArray(options.env) ? options.env : []
    const parsedDriver = parseDriver(step.driver)
    return {
      id: nextStepId(),
      name: String(step.name ?? nextStepName(index)),
      type,
      sourcePath: String(run.path ?? ''),
      // The field holds one entry per line, so one with a line break is read as
      // several, which the Design-loss check flags.
      prepare: Array.isArray(run.prepare) ? run.prepare.flatMap(argv => prepareLineFromYaml(argv).split('\n')) : [],
      reusePrepare: run.reuse_prepare === true,
      deps: Array.isArray(run.deps) ? run.deps.map(String) : [],
      dependsOn: Array.isArray(step.depends_on) ? step.depends_on.map(String) : [],
      command: Array.isArray(run.command) ? run.command.map(String) : [],
      inputs: artifacts('inputs').map(input => ({ name: stringValue(input.name), from: stringValue(input.from) })),
      outputs: artifacts('outputs').map(output => ({ name: stringValue(output.name), path: stringValue(output.path) })),
      params: Object.entries(paramsObject).map(([key, value]) => ({ key, value: String(value) })),
      env: envValues.map(envVarDraftFromYamlEntry),
      cpu: parsedDriver.cpu,
      memory: parsedDriver.memory,
      gpu: parsedDriver.gpu,
      driver: parsedDriver,
    }
  })

  const sourceStep = rawSteps
    .map(value => ((value as Record<string, unknown>).run ?? {}) as Record<string, unknown>)
    .find(run => String(run.source ?? '') === 'git')
  const source = sourceStep ? {
    type: 'git' as const,
    repo: String(sourceStep.repo ?? ''),
    branch: String(sourceStep.branch ?? ''),
    credentialRef: String(sourceStep.credentialRef ?? ''),
  } : undefined

  return {
    name: String(document?.metadata?.name ?? 'my-pipeline'),
    steps,
    source,
    defaults: parseDriver(document?.spec?.defaults?.driver),
    ...(document?.spec?.parameters && { parameters: document.spec.parameters }),
    ...(document?.spec?.metrics && { metrics: document.spec.metrics }),
  }
}

function firstYamlDifference(source: unknown, generated: unknown, path = '$'): string | null {
  if (Object.is(source, generated)) return null

  if (Array.isArray(source) || Array.isArray(generated)) {
    if (!Array.isArray(source) || !Array.isArray(generated)) return path
    if (source.length !== generated.length) return path
    for (let index = 0; index < source.length; index += 1) {
      const difference = firstYamlDifference(source[index], generated[index], `${path}[${index}]`)
      if (difference) return difference
    }
    return null
  }

  if (
    source !== null && generated !== null
    && typeof source === 'object' && typeof generated === 'object'
  ) {
    const sourceObject = source as Record<string, unknown>
    const generatedObject = generated as Record<string, unknown>
    const keys = Array.from(new Set([
      ...Object.keys(sourceObject),
      ...Object.keys(generatedObject),
    ])).sort()
    for (const key of keys) {
      if (!(key in sourceObject) || !(key in generatedObject)) {
        return path === '$' ? key : `${path}.${key}`
      }
      const childPath = path === '$' ? key : `${path}.${key}`
      const difference = firstYamlDifference(sourceObject[key], generatedObject[key], childPath)
      if (difference) return difference
    }
    return null
  }

  // Any scalar change is lossy. Return only the path so credential-backed
  // environment values never leak into an error message.
  return path
}

/**
 * Returns the first semantic value that the Design editor would change or
 * discard when it regenerates YAML. Formatting, comments, quoting, and map
 * key order are intentionally ignored by comparing parsed YAML values. Read
 * as YAML 1.1, 0777, 1_000 and an unquoted date have the types the server
 * gives them.
 */
export function findPipelineDraftYamlDifference(yaml: string, draft: PipelineDraft): string | null {
  const source = parseExactYAML(yaml || '', { version: '1.1', stringKeys: true }) as unknown
  const generated = parseExactYAML(buildPipelineDraftYaml(draft), { version: '1.1', stringKeys: true }) as unknown
  return firstYamlDifference(source, generated)
}

function formatArtifactBlock<F extends 'from' | 'path'>(key: string, field: F, items: ({ name: string } & Record<F, string>)[]): string[] {
  if (items.length === 0) return []
  const lines = [`      ${key}:`]
  for (const item of items) {
    lines.push(`        - name: ${JSON.stringify(item.name.trim() || 'item')}`)
    if (item[field].trim()) lines.push(`          ${field}: ${JSON.stringify(item[field].trim())}`)
  }
  return lines
}

// A parameter that is a JSON number or boolean is written as one, so the
// step's params file (JSON) gets that type; any other text is a string.
function paramScalar(value: string): string {
  return /^(?:true|false|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][-+]?\d+)?)$/.test(value) ? value : JSON.stringify(value)
}

function formatParamsBlock(items: Record<string, string>): string[] {
  const keys = Object.keys(items).filter(k => k.trim())
  if (keys.length === 0) return []
  return ['      params:', ...keys.sort().map(key => `        ${JSON.stringify(key)}: ${paramScalar(items[key])}`)]
}

function appendDriverYaml(
  lines: string[],
  indent: string,
  driver: PipelineDriverDraft,
  resources: { cpu: string, memory: string, gpu: string },
) {
  const placement = {
    runtime: driver.placementRuntime.trim(),
  }
  const k8s = {
    image: driver.k8sImage.trim(),
    namespace: driver.k8sNamespace.trim(),
    replicas: driver.k8sReplicas.trim(),
    image_pull_policy: driver.k8sImagePullPolicy.trim(),
  }
  const docker = {
    image: driver.dockerImage.trim(),
    cpus: driver.dockerCPUs.trim(),
    mem_limit: driver.dockerMemLimit.trim(),
    shm_size: driver.dockerShmSize.trim(),
  }
  const process = {
    env: driver.processEnv.trim(),
    gpus: driver.processGPUs.trim(),
  }
  const resourceValues = {
    cpu: resources.cpu.trim(),
    memory: resources.memory.trim(),
    gpu: resources.gpu.trim(),
  }
  const hasPlacement = Object.values(placement).some(Boolean)
  const hasResources = Object.values(resourceValues).some(Boolean)
  const hasK8s = Object.values(k8s).some(Boolean) || hasResources
  const hasDocker = Object.values(docker).some(Boolean)
  const hasProcess = Object.values(process).some(Boolean)
  if (!hasPlacement && !hasK8s && !hasDocker && !hasProcess) return

  lines.push(`${indent}driver:`)
  if (hasPlacement) {
    lines.push(`${indent}  placement:`)
    for (const [key, value] of Object.entries(placement)) {
      if (value) lines.push(`${indent}    ${key}: ${JSON.stringify(value)}`)
    }
  }
  if (hasK8s) {
    lines.push(`${indent}  k8s:`)
    for (const [key, value] of Object.entries(k8s)) {
      if (!value) continue
      lines.push(`${indent}    ${key}: ${key === 'replicas' && /^\d+$/.test(value) ? value : JSON.stringify(value)}`)
    }
    if (hasResources) {
      lines.push(`${indent}    resources:`)
      for (const [key, value] of Object.entries(resourceValues)) {
        if (value) lines.push(`${indent}      ${key}: ${JSON.stringify(value)}`)
      }
    }
  }
  if (hasDocker) {
    lines.push(`${indent}  docker:`)
    for (const [key, value] of Object.entries(docker)) {
      if (value) lines.push(`${indent}    ${key}: ${JSON.stringify(value)}`)
    }
  }
  if (hasProcess) {
    lines.push(`${indent}  process:`)
    for (const [key, value] of Object.entries(process)) {
      if (value) lines.push(`${indent}    ${key}: ${JSON.stringify(value)}`)
    }
  }
}

// A script keeps its lines, as a YAML block, so it can be read and edited there.
// Not one that starts with a blank: the server's YAML reader refuses a block
// whose first line starts with a tab.
function commandArgLines(arg: string): string[] {
  if (!/^\S.*\n/.test(arg)) return [`          - ${JSON.stringify(arg)}`]
  const block = stringifyYAML([arg], { version: '1.1', lineWidth: 0 }).replace(/\n$/, '')
  return block.split('\n').map(line => line && `          ${line}`)
}

export function buildPipelineDraftYaml(draft: PipelineDraft): string {
  const name = draft.name.trim() || 'my-pipeline'
  const steps = draft.steps
  const lines: string[] = [
    'apiVersion: piper/v1',
    'kind: Pipeline',
    'metadata:',
    `  name: ${JSON.stringify(name)}`,
    'spec:',
  ]
  const defaultsLines: string[] = []
  appendDriverYaml(defaultsLines, '    ', draft.defaults, draft.defaults)
  if (defaultsLines.length > 0) {
    lines.push('  defaults:', ...defaultsLines)
  }
  const declared = { ...(draft.parameters && { parameters: draft.parameters }), ...(draft.metrics && { metrics: draft.metrics }) }
  if (Object.keys(declared).length > 0) {
    const block = stringifyYAML(declared, { version: '1.1', lineWidth: 0 }).trimEnd()
    lines.push(...block.split('\n').map(line => line && `  ${line}`))
  }
  lines.push('  steps:')

  for (const step of steps) {
    const stepName = step.name.trim() || 'task'
    const dependsOn = step.dependsOn.map(dep => dep.trim()).filter(Boolean)
    const params = Object.fromEntries(step.params.map(param => [param.key.trim(), param.value]))
    lines.push(`    - name: ${JSON.stringify(stepName)}`)
    if (dependsOn.length > 0) {
      lines.push(`      depends_on: [${dependsOn.map(d => JSON.stringify(d)).join(', ')}]`)
    }
    lines.push('      run:')
    if (draft.source?.type === 'git') {
      lines.push(`        source: git`)
      lines.push(`        repo: ${JSON.stringify(draft.source.repo)}`)
      if (draft.source.branch.trim()) lines.push(`        branch: ${JSON.stringify(draft.source.branch.trim())}`)
      if (draft.source.credentialRef.trim()) lines.push(`        credentialRef: ${JSON.stringify(draft.source.credentialRef.trim())}`)
    }
    const deps = step.deps.map(d => d.trim()).filter(Boolean)
    const prepare = step.prepare.map(line => line.trim()).filter(Boolean)
    if (step.sourcePath.trim()) lines.push(`        path: ${JSON.stringify(step.sourcePath.trim())}`)
    if (prepare.length > 0) {
      lines.push('        prepare:')
      for (const line of prepare) {
        lines.push(`          - ["sh", "-c", ${JSON.stringify(line)}]`)
      }
    }
    if (step.reusePrepare) lines.push('        reuse_prepare: true')
    if (step.command.length > 0) {
      lines.push('        command:')
      for (const arg of step.command) {
        lines.push(...commandArgLines(arg))
      }
    }
    if (deps.length > 0) {
      lines.push('        deps:')
      for (const dep of deps) {
        lines.push(`          - ${JSON.stringify(dep)}`)
      }
    }
    lines.push(...formatParamsBlock(params))
    appendEnvOptionsYaml(lines, '      ', step.env)
    lines.push(...formatArtifactBlock('inputs', 'from', step.inputs))
    lines.push(...formatArtifactBlock('outputs', 'path', step.outputs))
    appendDriverYaml(lines, '      ', step.driver, step)
  }

  return `${lines.join('\n')}\n`
}

export function validatePipelineDraft(draft: PipelineDraft): string[] {
  const messages: string[] = []
  if (!draft.name.trim()) messages.push('Pipeline name is required.')
  if (draft.steps.length === 0) messages.push('At least one task is required.')

  const seen = new Set<string>()
  for (const step of draft.steps) {
    if (!step.name.trim()) {
      messages.push('Task name is required.')
      continue
    }
    if (seen.has(step.name)) {
      messages.push(`Duplicate task name: ${step.name}`)
    }
    seen.add(step.name)
    if ((step.type === 'notebook' || step.type === 'python') && !step.sourcePath.trim()) {
      messages.push(`Task "${step.name}" needs a source file.`)
    } else if (!draft.source && !step.sourcePath.trim() && [...step.command, ...step.prepare].some(arg => arg.includes('PIPER_SCRIPT_PATH'))) {
      // A task read back from YAML has no palette type, only a path. The
      // server rejects $PIPER_SCRIPT_PATH without one; say so before submit.
      messages.push(`Task "${step.name}" uses $PIPER_SCRIPT_PATH but has no source file.`)
    }
    const makesPreparedDir = step.prepare.some(line => line.includes('PIPER_PREPARED_DIR'))
    if (step.reusePrepare && !makesPreparedDir) {
      messages.push(`Task "${step.name}" reuses its prepared environment, but no Prepare line writes to $PIPER_PREPARED_DIR.`)
    } else if (!step.reusePrepare && (makesPreparedDir || step.command.some(arg => arg.includes('PIPER_PREPARED_DIR')))) {
      messages.push(`Task "${step.name}" uses $PIPER_PREPARED_DIR but does not reuse its prepared environment.`)
    }
    if (!commandText(step.command).trim()) {
      messages.push(`Task "${step.name}" needs a command.`)
    }
    const keys = step.params.map(param => param.key.trim())
    const repeated = keys.find((key, index) => key && keys.indexOf(key) < index)
    if (repeated) messages.push(`Task "${step.name}" has two parameters named "${repeated}".`)
    for (const problem of step.env.map(envVarProblem).filter(Boolean)) messages.push(`Task "${step.name}": ${problem}`)
  }

  for (const step of draft.steps) {
    for (const dep of step.dependsOn) {
      if (!seen.has(dep)) messages.push(`Task "${step.name}" depends on unknown task "${dep}"`)
    }
  }

  return messages
}
