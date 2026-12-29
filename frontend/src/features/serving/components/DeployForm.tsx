// serving feature — Deploy form component
import { useMemo, useState } from 'react'
import {
  DataBodyTemplate,
  FormField,
  Select, SelectTrigger, SelectContent, SelectItem, SelectValue,
  Tabs, TabsList, TabsTrigger,
} from '@loykin/designkit'
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm, useWatch, type FieldErrors } from 'react-hook-form'
import { Plus } from 'lucide-react'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { YamlMirror } from '@/components/ui/yaml-mirror'
import { EnvironmentSection } from '@/features/credentials/components/EnvironmentSection'
import { RunArtifactFields } from '@/features/runs/components/RunArtifactFields'
import { OwnedRuntime } from '@/features/system/components/OwnedRuntime'
import { envVarSchema } from '@/shared/env'
import { imageProblem, runtimeFieldsShape } from '@/shared/workloadForm'
import { useCreateService } from '../hooks'
import { useUploads } from '@/features/uploads/hooks'
import { useProjectId } from '@/features/projects/context'
import { Link } from '@/lib/router'
import { buildYAML, defaultForm, requirementsLine, serverTemplates, templateFields, type FormState, type ModelSource } from '../editor'
import { ApiError } from '@/lib/api'
import { errorMessage } from '@/lib/format'
import { CommandInput } from '@/shared/components/CommandInput'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { PrepareField } from '@/shared/components/PrepareField'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { RuntimeFieldset } from '@/shared/components/RuntimeFieldset'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'

interface DeployFormProps {
  /** The run artifact or uploaded model to deploy, filled in to start with. */
  source?: Pick<FormState, 'pipeline' | 'run' | 'step' | 'artifact'> | Pick<FormState, 'modelSource' | 'upload'>
  /** The image to start with: the one its task ran in. */
  image?: string
  onClose: () => void
  onDeployed: () => void
}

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
  ...runtimeFieldsShape,
  prepare: z.string(),
  command: z.string().trim().min(1, 'Command is required.'),
  port: z.string().regex(/^\d*$/, 'Port must be a number.').refine(value => {
    if (!value) return true
    const port = Number(value)
    return port > 0 && port <= 65535
  }, 'Port must be between 1 and 65535.'),
  healthPath: z.string().trim().min(1, 'Health path is required.'),
  k8sReplicas: z.string(),
}).superRefine((values, context) => {
  if (values.modelSource === 'upload') {
    if (!values.upload) context.addIssue({ code: 'custom', path: ['upload'], message: 'Model is required.' })
  } else {
    if (!values.pipeline) context.addIssue({ code: 'custom', path: ['pipeline'], message: 'Pipeline is required.' })
    if (!values.step) context.addIssue({ code: 'custom', path: ['step'], message: 'Step is required.' })
    if (!values.artifact) context.addIssue({ code: 'custom', path: ['artifact'], message: 'Artifact is required.' })
  }
  const image = imageProblem(values.image, runtime)
  if (image) context.addIssue({ code: 'custom', path: ['image'], message: image })
  if (runtime !== 'k8s') return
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
  uploads: string[]
  /** Error from loading the project's uploads, shown with Retry. */
  uploadsError: unknown
  onRetryUploads: () => void
  setFields: (changes: Partial<FormState>) => void
}

const MODEL_SOURCES: { value: ModelSource; label: string }[] = [
  { value: 'artifact', label: 'Pipeline Artifact' },
  { value: 'upload', label: 'Uploaded Model' },
]

function ModelSourceSection({ form, errors, uploads, uploadsError, onRetryUploads, setFields }: ModelSourceSectionProps) {
  const projectId = useProjectId()
  return (
    <DataBodyTemplate.Group layout="stacked" title="Model Source">
      <FormField label="Source" htmlFor="deploy-model-source">
        <Select items={MODEL_SOURCES} value={form.modelSource} onValueChange={v => setFields({ modelSource: (v ?? 'artifact') as ModelSource })}>
          <SelectTrigger id="deploy-model-source" size="sm" className="h-8 text-sm"><SelectValue /></SelectTrigger>
          <SelectContent>
            {MODEL_SOURCES.map(o => <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>)}
          </SelectContent>
        </Select>
      </FormField>
      {form.modelSource === 'upload' ? (
        <>
          {uploadsError ? (
            <QueryErrorNotice message="Failed to load models" error={uploadsError} onRetry={onRetryUploads} />
          ) : null}
          <FormField
            label="Model"
            htmlFor="deploy-upload"
            error={errors.upload?.message}
            helperText={uploads.length === 0
              ? <>No uploaded models in this project yet — add one in <Link to={`/projects/${projectId}/uploads`} className="underline">Service → Models</Link>.</>
              : undefined}
          >
            <Select value={form.upload} onValueChange={v => setFields({ upload: v ?? '' })} disabled={uploads.length === 0}>
              <SelectTrigger id="deploy-upload" size="sm" className="h-8 text-sm"><SelectValue placeholder="— select model —" /></SelectTrigger>
              <SelectContent>
                {uploads.map(u => <SelectItem key={u} value={u}>{u}</SelectItem>)}
              </SelectContent>
            </Select>
          </FormField>
        </>
      ) : (
        <RunArtifactFields
          idPrefix="deploy"
          value={form}
          errors={errors}
          runHelp="latest is the newest successful run at the time you deploy. Later runs do not change the service."
          onChange={setFields}
        />
      )}
    </DataBodyTemplate.Group>
  )
}

// ─── RuntimeSection ─────────────────────────────────────────────────────────

interface RuntimeSectionProps {
  form: FormState
  errors: FieldErrors<FormState>
  setFields: (changes: Partial<FormState>) => void
  runtime: string
}

function RuntimeSection({ form, errors, setFields, runtime }: RuntimeSectionProps) {
  // A template is what it says only while its fields are untouched.
  const setTemplateField = (changes: Partial<FormState>) => setFields({ ...changes, templateKey: 'custom' })
  return (
    <DataBodyTemplate.Group layout="stacked" title="Runtime">
      <div className="flex flex-wrap gap-1.5">
        {Object.entries(serverTemplates(runtime)).map(([key, tpl]) => (
          <Button
            key={key}
            type="button"
            size="sm"
            variant={form.templateKey === key ? 'default' : 'outline'}
            title={tpl.description}
            onClick={() => setFields(templateFields(runtime, key))}
            className="rounded-full"
          >
            {tpl.label}
          </Button>
        ))}
      </div>

      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <FormField label="Port" htmlFor="deploy-port" error={errors.port?.message} helperText="The server your command starts must listen on $PIPER_SERVICE_PORT. If it has a fixed port, write that here.">
          <Input
            id="deploy-port"
            className="h-8 text-sm"
            value={form.port}
            placeholder="Chosen by Piper"
            onChange={e => setTemplateField({ port: e.target.value })}
            aria-invalid={!!errors.port}
          />
        </FormField>
        <FormField label="Health Path" htmlFor="deploy-health-path" error={errors.healthPath?.message}>
          <Input id="deploy-health-path" className="h-8 text-sm" value={form.healthPath} onChange={e => setTemplateField({ healthPath: e.target.value })} />
        </FormField>
      </div>

      <RuntimeFieldset idPrefix="deploy" runtime={runtime} value={form} imageError={errors.image?.message} onChange={setFields}>
        <FormField label="Replicas" htmlFor="deploy-k8s-replicas" error={errors.k8sReplicas?.message}>
          <Input
            id="deploy-k8s-replicas"
            className="h-8 text-sm"
            type="number"
            min="1"
            value={form.k8sReplicas}
            onChange={e => setFields({ k8sReplicas: e.target.value })}
            aria-invalid={!!errors.k8sReplicas}
          />
        </FormField>
      </RuntimeFieldset>

      <PrepareField id="deploy-prepare" value={form.prepare} onChange={prepare => setTemplateField({ prepare })}>
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => setTemplateField({ prepare: [form.prepare, requirementsLine(runtime)].filter(Boolean).join('\n') })}
        >
          <Plus size={14} className="mr-1.5" /> pip
        </Button>
      </PrepareField>
      <FormField label="Command" htmlFor="deploy-command" error={errors.command?.message}>
        <CommandInput
          value={form.command}
          onChange={value => setTemplateField({ command: value })}
          note={<><code>$PIPER_MODEL_DIR</code> is the folder with the files of the model selected above. Piper adds no server to it: a script the command starts, such as <code>serve.py</code>, is one you put there.</>}
        />
      </FormField>
    </DataBodyTemplate.Group>
  )
}

// ─── DeployForm ─────────────────────────────────────────────────────────────

export function DeployForm(props: DeployFormProps) {
  return (
    <OwnedRuntime>
      {(runtime, namespace) => <RuntimeDeployForm {...props} runtime={runtime} namespace={namespace} />}
    </OwnedRuntime>
  )
}

function RuntimeDeployForm({ source, image, onClose, onDeployed, runtime, namespace }: DeployFormProps & { runtime: string; namespace?: string }) {
  const { mutateAsync: deploy, isPending: deploying } = useCreateService()
  const uploadsQuery = useUploads()
  // Stable identity for the Select's option list (see RunArtifactFields).
  const uploadNames = useMemo(() => (uploadsQuery.data ?? []).map(u => u.name), [uploadsQuery.data])

  const [tab, setTab] = useState<'form' | 'yaml'>('form')
  const [defaultValues] = useState<FormState>(() => {
    const values = defaultForm(runtime)
    return { ...values, k8sNamespace: namespace ?? values.k8sNamespace, image: image ?? values.image, ...source }
  })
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

  function setFields(changes: Partial<FormState>) {
    // Write only changed fields, never replay a stale form copy.
    for (const [field, fieldValue] of Object.entries(changes) as [keyof FormState, FormState[keyof FormState]][]) {
      // After a failed submit, re-check as the user edits so a fixed field
      // drops its error instead of staying red until the next submit.
      setValue(field, fieldValue, { shouldDirty: true, shouldValidate: isSubmitted })
    }
    setYaml(buildYAML(getValues(), runtime))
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
              onChange={value => setFields({ name: value })}
            />

            <ModelSourceSection
              form={form}
              errors={errors}
              uploads={uploadNames}
              uploadsError={uploadsQuery.error}
              onRetryUploads={() => void uploadsQuery.refetch()}
              setFields={setFields}
            />

            <RuntimeSection
              form={form}
              errors={errors}
              setFields={setFields}
              runtime={runtime}
            />

            <EnvironmentSection
              items={form.env}
              errors={errors.env}
              onChange={env => setFields({ env })}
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
