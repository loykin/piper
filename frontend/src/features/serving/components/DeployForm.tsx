// serving feature — Deploy form component
import { useMemo, useState } from 'react'
import {
  DataBodyTemplate,
  FormField,
  Select, SelectTrigger, SelectContent, SelectItem, SelectValue,
  Tabs, TabsList, TabsTrigger,
} from '@loykin/designkit'
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm, useWatch, type FieldErrors, type UseFormSetValue } from 'react-hook-form'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { YamlMirror } from '@/components/ui/yaml-mirror'
import { EnvVarEditor } from '@/features/credentials/components/EnvVarEditor'
import { emptyEnvVarDraft, type EnvVarDraft } from '@/shared/env'
import { useAutoSelectSole } from '@/shared/hooks/useAutoSelectSole'
import { useRunArtifacts, useRuns } from '@/features/runs/hooks'
import type { Run } from '@/features/runs/api'
import { useCreateService } from '../hooks'
import { useProjectSystemSettings } from '@/features/system/hooks'
import { useUploads } from '@/features/uploads/hooks'
import { useProjectId } from '@/features/projects/context'
import { Link } from '@/lib/router'
import { buildYAML, DEFAULT_FORM, runtimeTemplates, type FormState, type ModelSource } from '../editor'
import { ApiError } from '@/lib/api'
import { errorMessage, fmtDay } from '@/lib/format'
import { CommandInput } from '@/shared/components/CommandInput'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { resourceState } from '@/shared/queryState'

interface DeployFormProps {
  onClose: () => void
  onDeployed: () => void
}

const envVarSchema = z.object({
  name: z.string(),
  value: z.string(),
  source: z.enum(['value', 'credential']),
  credentialName: z.string(),
  credentialKey: z.string(),
})

// The installation's runtime decides which fields are required: Kubernetes
// needs an image and replicas, docker needs an image.
const deployFormSchema = (runtime: string) => z.object({
  name: z.string().trim().min(1, 'Service name is required.'),
  env: z.array(envVarSchema),
  modelSource: z.enum(['artifact', 'upload']),
  upload: z.string(),
  pipeline: z.string(),
  run: z.string().min(1),
  step: z.string(),
  artifact: z.string(),
  templateKey: z.string(),
  k8sImage: z.string(),
  dockerImage: z.string(),
  command: z.string().trim().min(1, 'Command is required.'),
  port: z.string().regex(/^\d+$/, 'Port must be a number.').refine(value => {
    const port = Number(value)
    return port > 0 && port <= 65535
  }, 'Port must be between 1 and 65535.'),
  healthPath: z.string().trim().min(1, 'Health path is required.'),
  k8sNamespace: z.string(),
  k8sReplicas: z.string(),
  k8sCPU: z.string(),
  k8sMemory: z.string(),
  k8sGPU: z.string(),
  k8sImagePullPolicy: z.string(),
}).superRefine((values, context) => {
  if (values.modelSource === 'upload') {
    if (!values.upload) context.addIssue({ code: 'custom', path: ['upload'], message: 'Upload is required.' })
  } else {
    if (!values.pipeline) context.addIssue({ code: 'custom', path: ['pipeline'], message: 'Pipeline is required.' })
    if (!values.step) context.addIssue({ code: 'custom', path: ['step'], message: 'Step is required.' })
    if (!values.artifact) context.addIssue({ code: 'custom', path: ['artifact'], message: 'Artifact is required.' })
  }
  if (runtime === 'docker' && !values.dockerImage.trim()) {
    context.addIssue({ code: 'custom', path: ['dockerImage'], message: 'Container image is required for a Docker deploy.' })
  }
  if (runtime !== 'k8s') return
  if (!values.k8sImage.trim()) {
    context.addIssue({ code: 'custom', path: ['k8sImage'], message: 'Container image is required for Kubernetes.' })
  }
  if (!/^[1-9]\d*$/.test(values.k8sReplicas)) {
    context.addIssue({ code: 'custom', path: ['k8sReplicas'], message: 'Replicas must be at least 1.' })
  }
})

// ─── ServiceSection ─────────────────────────────────────────────────────────

interface ServiceSectionProps {
  name: string
  error?: string
  onChange: (value: string) => void
}

function ServiceSection({ name, error, onChange }: ServiceSectionProps) {
  return (
    <DataBodyTemplate.Group layout="stacked" title="Service">
      <FormField label="Service Name" htmlFor="deploy-service-name" error={error}>
        <Input
          id="deploy-service-name"
          className="h-8 text-sm"
          value={name}
          onChange={e => onChange(e.target.value)}
          placeholder="my-model"
          aria-invalid={!!error}
        />
      </FormField>
    </DataBodyTemplate.Group>
  )
}

// ─── ModelSourceSection ─────────────────────────────────────────────────────

interface ModelSourceSectionProps {
  form: FormState
  errors: FieldErrors<FormState>
  pipelines: string[]
  pipelineRuns: Run[]
  steps: string[]
  artifactNames: string[]
  /** Error from loading the selected run's artifacts, shown with Retry. */
  artifactsError: unknown
  onRetryArtifacts: () => void
  uploads: string[]
  /** Error from loading the project's uploads, shown with Retry. */
  uploadsError: unknown
  onRetryUploads: () => void
  setField: <K extends keyof FormState>(key: K, value: FormState[K]) => void
}

const MODEL_SOURCES: { value: ModelSource; label: string }[] = [
  { value: 'artifact', label: 'Pipeline artifact' },
  { value: 'upload', label: 'Upload' },
]

function ModelSourceSection(props: ModelSourceSectionProps) {
  const { form, errors, uploads, uploadsError, onRetryUploads, setField } = props
  const projectId = useProjectId()
  return (
    <DataBodyTemplate.Group layout="stacked" title="Model Source">
      <FormField label="Source" htmlFor="deploy-model-source">
        <Select items={MODEL_SOURCES} value={form.modelSource} onValueChange={v => setField('modelSource', (v ?? 'artifact') as ModelSource)}>
          <SelectTrigger id="deploy-model-source" size="sm" className="h-8 text-sm"><SelectValue /></SelectTrigger>
          <SelectContent>
            {MODEL_SOURCES.map(o => <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>)}
          </SelectContent>
        </Select>
      </FormField>
      {form.modelSource === 'upload' ? (
        <>
          {uploadsError ? (
            <QueryErrorNotice message="Failed to load uploads" error={uploadsError} onRetry={onRetryUploads} />
          ) : null}
          <FormField
            label="Upload"
            htmlFor="deploy-upload"
            error={errors.upload?.message}
            helperText={uploads.length === 0
              ? <>No uploads in this project yet — add one in <Link to={`/projects/${projectId}/uploads`} className="underline">Data → Uploads</Link>.</>
              : undefined}
          >
            <Select value={form.upload} onValueChange={v => setField('upload', v ?? '')} disabled={uploads.length === 0}>
              <SelectTrigger id="deploy-upload" size="sm" className="h-8 text-sm"><SelectValue placeholder="— select upload —" /></SelectTrigger>
              <SelectContent>
                {uploads.map(u => <SelectItem key={u} value={u}>{u}</SelectItem>)}
              </SelectContent>
            </Select>
          </FormField>
        </>
      ) : (
        <ArtifactSourceFields {...props} />
      )}
    </DataBodyTemplate.Group>
  )
}

function ArtifactSourceFields({ form, errors, pipelines, pipelineRuns, steps, artifactNames, artifactsError, onRetryArtifacts, setField }: ModelSourceSectionProps) {
  // Auto-apply the sole option instead of relying on an interaction the
  // Select component won't commit — a pipeline with one step producing one
  // artifact is an entirely ordinary shape (see useAutoSelectSole).
  useAutoSelectSole(pipelines, form.pipeline, p => p, v => setField('pipeline', v))
  useAutoSelectSole(steps, form.step, s => s, v => setField('step', v))
  useAutoSelectSole(artifactNames, form.artifact, a => a, v => setField('artifact', v))
  return (
    <>
      {artifactsError ? (
        <QueryErrorNotice message="Failed to load run artifacts" error={artifactsError} onRetry={onRetryArtifacts} />
      ) : null}
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <FormField label="Pipeline" htmlFor="deploy-pipeline" error={errors.pipeline?.message}>
          {pipelines.length === 1 ? (
            <Input id="deploy-pipeline" className="h-8 text-sm" value={pipelines[0]} disabled readOnly />
          ) : (
            <Select value={form.pipeline} onValueChange={v => setField('pipeline', v ?? '')}>
              <SelectTrigger id="deploy-pipeline" size="sm" className="h-8 text-sm"><SelectValue placeholder="— select pipeline —" /></SelectTrigger>
              <SelectContent>
                {pipelines.map(p => <SelectItem key={p} value={p}>{p}</SelectItem>)}
              </SelectContent>
            </Select>
          )}
        </FormField>
        <FormField label="Run" htmlFor="deploy-run">
          <Select
            items={[
              { value: 'latest', label: 'latest' },
              ...pipelineRuns.map(r => ({
                value: r.id,
                label: `${r.id.slice(0, 20)}… ${r.started_at ? fmtDay(r.started_at) : ''}`,
              })),
            ]}
            value={form.run}
            onValueChange={v => setField('run', v ?? '')}
            disabled={!form.pipeline}
          >
            <SelectTrigger id="deploy-run" size="sm" className="h-8 text-sm"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="latest">latest</SelectItem>
              {pipelineRuns.map(r => (
                <SelectItem key={r.id} value={r.id}>
                  {r.id.slice(0, 20)}… {r.started_at ? fmtDay(r.started_at) : ''}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </FormField>
      </div>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <FormField label="Step" htmlFor="deploy-step" error={errors.step?.message}>
          {steps.length === 1 ? (
            <Input id="deploy-step" className="h-8 text-sm" value={steps[0]} disabled readOnly />
          ) : (
            <Select value={form.step} onValueChange={v => setField('step', v ?? '')} disabled={steps.length === 0}>
              <SelectTrigger id="deploy-step" size="sm" className="h-8 text-sm"><SelectValue placeholder="— select step —" /></SelectTrigger>
              <SelectContent>
                {steps.map(s => <SelectItem key={s} value={s}>{s}</SelectItem>)}
              </SelectContent>
            </Select>
          )}
        </FormField>
        <FormField label="Artifact" htmlFor="deploy-artifact" error={errors.artifact?.message}>
          {artifactNames.length === 1 ? (
            <Input id="deploy-artifact" className="h-8 text-sm" value={artifactNames[0]} disabled readOnly />
          ) : (
          <Select value={form.artifact} onValueChange={v => setField('artifact', v ?? '')} disabled={artifactNames.length === 0}>
            <SelectTrigger id="deploy-artifact" size="sm" className="h-8 text-sm"><SelectValue placeholder="— select artifact —" /></SelectTrigger>
            <SelectContent>
              {artifactNames.map(a => <SelectItem key={a} value={a}>{a}</SelectItem>)}
            </SelectContent>
          </Select>
          )}
        </FormField>
      </div>
    </>
  )
}

// ─── RuntimeSection ─────────────────────────────────────────────────────────

interface RuntimeSectionProps {
  form: FormState
  errors: FieldErrors<FormState>
  setField: <K extends keyof FormState>(key: K, value: FormState[K]) => void
  setValue: UseFormSetValue<FormState>
  setYaml: (yaml: string) => void
  runtime: string
  revalidate: boolean
}

function RuntimeSection({
  form, errors, setField, setValue, setYaml,
  runtime, revalidate,
}: RuntimeSectionProps) {
  return (
    <DataBodyTemplate.Group layout="stacked" title="Runtime">
      <div className="flex flex-wrap gap-1.5">
        {runtimeTemplates(runtime).map(([key, tpl]) => (
          <Button
            key={key}
            type="button"
            size="sm"
            variant={form.templateKey === key ? 'default' : 'outline'}
            title={tpl.description}
            onClick={() => {
              const next = {
                ...form,
                templateKey: key,
                k8sImage: tpl.image,
                command: tpl.command,
                port: tpl.port,
                healthPath: tpl.healthPath,
              }
              for (const [field, fieldValue] of Object.entries(next) as [keyof FormState, FormState[keyof FormState]][]) {
                setValue(field, fieldValue, { shouldDirty: true, shouldValidate: revalidate })
              }
              setYaml(buildYAML(next, runtime))
            }}
            className="rounded-full"
          >
            {tpl.label}
          </Button>
        ))}
      </div>

      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <FormField label="Port" htmlFor="deploy-port" error={errors.port?.message}>
          <Input
            id="deploy-port"
            className="h-8 text-sm"
            value={form.port}
            onChange={e => setField('port', e.target.value)}
            aria-invalid={!!errors.port}
          />
        </FormField>
        <FormField label="Health Path" htmlFor="deploy-health-path" error={errors.healthPath?.message}>
          <Input id="deploy-health-path" className="h-8 text-sm" value={form.healthPath} onChange={e => setField('healthPath', e.target.value)} />
        </FormField>
      </div>

      {runtime === 'docker' && (
        <FormField label="Container Image" htmlFor="deploy-docker-image" error={errors.dockerImage?.message}>
          <Input
            id="deploy-docker-image"
            className="h-8 text-sm"
            value={form.dockerImage}
            onChange={e => setField('dockerImage', e.target.value)}
            placeholder="registry/image:tag"
            aria-invalid={!!errors.dockerImage}
          />
        </FormField>
      )}

      {runtime === 'k8s' && (
        <>
          <FormField label="Container Image" htmlFor="deploy-k8s-image" error={errors.k8sImage?.message}>
            <Input
              id="deploy-k8s-image"
              className="h-8 text-sm"
              value={form.k8sImage}
              onChange={e => setField('k8sImage', e.target.value)}
              placeholder="registry/image:tag"
              aria-invalid={!!errors.k8sImage}
            />
          </FormField>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <FormField label="Namespace" htmlFor="deploy-k8s-namespace">
              <Input id="deploy-k8s-namespace" className="h-8 text-sm" value={form.k8sNamespace} onChange={e => setField('k8sNamespace', e.target.value)} placeholder="default" />
            </FormField>
            <FormField label="Replicas" htmlFor="deploy-k8s-replicas" error={errors.k8sReplicas?.message}>
              <Input
                id="deploy-k8s-replicas"
                className="h-8 text-sm"
                type="number"
                min="1"
                value={form.k8sReplicas}
                onChange={e => setField('k8sReplicas', e.target.value)}
                aria-invalid={!!errors.k8sReplicas}
              />
            </FormField>
            <FormField label="Image Pull Policy" htmlFor="deploy-k8s-pull-policy">
              <Select value={form.k8sImagePullPolicy} onValueChange={v => setField('k8sImagePullPolicy', v ?? '')}>
                <SelectTrigger id="deploy-k8s-pull-policy" size="sm" className="h-8 text-sm"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="Always">Always</SelectItem>
                  <SelectItem value="IfNotPresent">IfNotPresent</SelectItem>
                  <SelectItem value="Never">Never</SelectItem>
                </SelectContent>
              </Select>
            </FormField>
          </div>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <FormField label="CPU" htmlFor="deploy-k8s-cpu" helperText="Optional — example only, leave blank to omit a CPU request.">
              <Input id="deploy-k8s-cpu" className="h-8 text-sm placeholder:italic" value={form.k8sCPU} onChange={e => setField('k8sCPU', e.target.value)} placeholder="2" />
            </FormField>
            <FormField label="Memory" htmlFor="deploy-k8s-memory" helperText="Optional — example only, leave blank to omit a memory request.">
              <Input id="deploy-k8s-memory" className="h-8 text-sm placeholder:italic" value={form.k8sMemory} onChange={e => setField('k8sMemory', e.target.value)} placeholder="4Gi" />
            </FormField>
            <FormField label="GPU" htmlFor="deploy-k8s-gpu" helperText="Optional — example only, leave blank to omit a GPU request.">
              <Input id="deploy-k8s-gpu" className="h-8 text-sm placeholder:italic" value={form.k8sGPU} onChange={e => setField('k8sGPU', e.target.value)} placeholder="1" />
            </FormField>
          </div>
        </>
      )}

      <FormField label="Command" htmlFor="deploy-command" error={errors.command?.message}>
        <CommandInput
          value={form.command}
          onChange={value => setField('command', value)}
          note={<><code>$PIPER_MODEL_DIR</code> points to the model folder.</>}
        />
      </FormField>
    </DataBodyTemplate.Group>
  )
}

// ─── EnvironmentSection ─────────────────────────────────────────────────────

interface EnvironmentSectionProps {
  items: EnvVarDraft[]
  onAdd: () => void
  onRemove: (rowIndex: number) => void
  onUpdate: (rowIndex: number, patch: Partial<EnvVarDraft>) => void
}

function EnvironmentSection({ items, onAdd, onRemove, onUpdate }: EnvironmentSectionProps) {
  return (
    <DataBodyTemplate.Group layout="stacked" title="Environment">
      <EnvVarEditor items={items} onAdd={onAdd} onRemove={onRemove} onUpdate={onUpdate} />
    </DataBodyTemplate.Group>
  )
}

// ─── DeployForm ─────────────────────────────────────────────────────────────

/**
 * The deploy form for the runtime this Piper installation owns. The fields
 * and the YAML depend on that runtime, so the form waits for the settings
 * rather than guessing one.
 */
export function DeployForm(props: DeployFormProps) {
  const settingsQuery = useProjectSystemSettings()
  const runtime = settingsQuery.data?.runtime
  if (!runtime) {
    const state = resourceState(settingsQuery)
    return (
      <DataBodyTemplate.Group layout="stacked">
        {state === 'failed' ? (
          <QueryErrorNotice message="Failed to load system settings" error={settingsQuery.error} onRetry={() => void settingsQuery.refetch()} />
        ) : (
          <p className="text-sm text-muted-foreground">{state === 'loading' ? 'Loading…' : 'System settings are not available.'}</p>
        )}
      </DataBodyTemplate.Group>
    )
  }
  return <RuntimeDeployForm {...props} runtime={runtime.type} namespace={runtime.namespaces?.[0] ?? DEFAULT_FORM.k8sNamespace} />
}

function RuntimeDeployForm({ onClose, onDeployed, runtime, namespace }: DeployFormProps & { runtime: string; namespace: string }) {
  const { data: allRuns = [] } = useRuns({ status: 'success' })
  const { mutateAsync: deploy, isPending: deploying } = useCreateService()
  const uploadsQuery = useUploads()
  // Stable identity for the Select's option list (see `pipelines` below).
  const uploadNames = useMemo(() => (uploadsQuery.data ?? []).map(u => u.name), [uploadsQuery.data])

  const [tab, setTab] = useState<'form' | 'yaml'>('form')
  const [defaultValues] = useState<FormState>(() => ({ ...DEFAULT_FORM, k8sNamespace: namespace }))
  const [yaml, setYaml] = useState(() => buildYAML(defaultValues, runtime))
  const [error, setError] = useState('')
  // A deploy the server refused because its name is in use, with its message.
  const [replacing, setReplacing] = useState<{ payload: string; message: string } | null>(null)
  const {
    control,
    setValue,
    getValues,
    handleSubmit,
    formState: { errors, isSubmitted },
  } = useForm<FormState>({
    resolver: zodResolver(deployFormSchema(runtime)),
    defaultValues,
  })
  const form = useWatch({ control, defaultValue: defaultValues }) as FormState

  // Stable array identities, same reasoning as `steps`/`artifactNames` below:
  // DeployForm re-renders on every keystroke/dropdown interaction (useWatch
  // snapshot changes each time), and a fresh array every render — even one
  // that's shallow-equal in content — makes Select re-register its options,
  // which can transiently desync the trigger's displayed value from the
  // still-correct react-hook-form value (the trigger flashes back to its
  // placeholder for a render even though `form.pipeline` never actually
  // changed). This was the root cause of the Pipeline field appearing to
  // reset the instant the Step Select was touched: `pipelines`/`pipelineRuns`
  // were recomputed as new arrays on every render, unlike `steps`/
  // `artifactNames` which already got this fix.
  const pipelines = useMemo(
    () => Array.from(new Set(allRuns.map(r => r.pipeline_name))).sort(),
    [allRuns],
  )
  const pipelineRuns = useMemo(
    () => allRuns.filter(r => r.pipeline_name === form.pipeline),
    [allRuns, form.pipeline],
  )
  const selectedRunID = form.pipeline
    ? (form.run === 'latest' ? pipelineRuns[0]?.id : form.run)
    : undefined

  const artifactsQuery = useRunArtifacts(selectedRunID ?? '')
  const artifacts = selectedRunID ? artifactsQuery.data : undefined

  // Stable array identities: Select's item collection is sensitive to option
  // list identity, and DeployForm re-renders on every keystroke/dropdown
  // interaction (react-hook-form's useWatch snapshot changes each time) —
  // without this, `steps`/`artifactNames` were a fresh array every render,
  // which could momentarily leave the Step Select's displayed value out of
  // sync with its (visually identical but reference-different) option list
  // the instant a sibling field like Artifact was touched.
  const steps = useMemo(() => artifacts?.map(sa => sa.step) ?? [], [artifacts])
  const artifactNames = useMemo(
    () => artifacts?.find(sa => sa.step === form.step)?.artifacts.map(a => a.name) ?? [],
    [artifacts, form.step],
  )

  function setField<K extends keyof FormState>(key: K, value: FormState[K]) {
    // Effects can select the sole pipeline and initialize the runtime in the
    // same render. Write only changed fields, never replay a stale form copy.
    const changes: Partial<FormState> = { [key]: value }
    if (key === 'pipeline') { changes.run = 'latest'; changes.step = ''; changes.artifact = '' }
    if (key === 'run') { changes.step = ''; changes.artifact = '' }
    if (key === 'step') { changes.artifact = '' }
    if (key === 'command' || key === 'port' || key === 'healthPath') changes.templateKey = 'custom'
    for (const [field, fieldValue] of Object.entries(changes) as [keyof FormState, FormState[keyof FormState]][]) {
      // After a failed submit, re-check as the user edits so a fixed field
      // drops its error instead of staying red until the next submit.
      setValue(field, fieldValue, { shouldDirty: true, shouldValidate: isSubmitted })
    }
    setYaml(buildYAML(getValues(), runtime))
  }

  function addEnv() {
    setField('env', [...form.env, emptyEnvVarDraft()])
  }

  function updateEnv(rowIndex: number, patch: Partial<EnvVarDraft>) {
    setField('env', form.env.map((item, i) => i === rowIndex ? { ...item, ...patch } : item))
  }

  function removeEnv(rowIndex: number) {
    setField('env', form.env.filter((_, i) => i !== rowIndex))
  }

  async function deployPayload(payload: string, replace = false) {
    setError('')
    if (!payload.trim()) { setError('YAML is required.'); return }
    try {
      await deploy({ yaml: payload.trim(), replace })
      onDeployed()
      onClose()
    } catch (e: unknown) {
      if (!replace && e instanceof ApiError && e.status === 409) setReplacing({ payload, message: e.message })
      else setError(errorMessage(e))
    }
  }

  async function handleDeploy(values: FormState) {
    await deployPayload(buildYAML(values, runtime))
  }

  function handleYamlSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    void deployPayload(yaml)
  }

  return (
    <>
      <Tabs
        value={tab}
        onValueChange={value => {
          const nextTab = value as 'form' | 'yaml'
          if (nextTab === 'yaml') setYaml(buildYAML(form, runtime))
          setTab(nextTab)
        }}
      >
        <TabsList>
          <TabsTrigger value="form">Form</TabsTrigger>
          <TabsTrigger value="yaml">YAML</TabsTrigger>
        </TabsList>
      </Tabs>

      <form
        className="contents"
        onSubmit={tab === 'form' ? handleSubmit(handleDeploy) : handleYamlSubmit}
        noValidate
      >
        {tab === 'form' ? (
          <>
            <ServiceSection
              name={form.name}
              error={errors.name?.message}
              onChange={value => setField('name', value)}
            />

            <ModelSourceSection
              form={form}
              errors={errors}
              pipelines={pipelines}
              pipelineRuns={pipelineRuns}
              steps={steps}
              artifactNames={artifactNames}
              artifactsError={selectedRunID ? artifactsQuery.error : null}
              onRetryArtifacts={() => void artifactsQuery.refetch()}
              uploads={uploadNames}
              uploadsError={uploadsQuery.error}
              onRetryUploads={() => void uploadsQuery.refetch()}
              setField={setField}
            />

            <RuntimeSection
              form={form}
              errors={errors}
              setField={setField}
              setValue={setValue}
              setYaml={setYaml}
              runtime={runtime}
              revalidate={isSubmitted}
            />

            <EnvironmentSection
              items={form.env}
              onAdd={addEnv}
              onRemove={removeEnv}
              onUpdate={updateEnv}
            />
          </>
        ) : (
          <DataBodyTemplate.Group layout="stacked" title="YAML">
            <YamlMirror
              className="bg-background"
              rows={20}
              value={yaml}
              onChange={e => setYaml(e.target.value)}
            />
          </DataBodyTemplate.Group>
        )}

        <FormSubmitBar
          verb="Deploy"
          noun="Service"
          pending={deploying}
          error={replacing ? '' : error}
          onCancel={onClose}
        />
      </form>

      <ConfirmDialog
        open={replacing !== null}
        onCancel={() => { setReplacing(null); setError('') }}
        verb="Replace"
        noun="service"
        description={replacing?.message}
        error={error}
        pending={deploying}
        onConfirm={() => { if (replacing) void deployPayload(replacing.payload, true) }}
      />
    </>
  )
}
