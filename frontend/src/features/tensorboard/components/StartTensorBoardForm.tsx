// tensorboard feature — Start form component
import { useState } from 'react'
import { DataBodyTemplate, FormField, Tabs, TabsList, TabsTrigger } from '@loykin/designkit'
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import { Input } from '@/components/ui/input'
import { YamlMirror } from '@/components/ui/yaml-mirror'
import { EnvironmentSection } from '@/features/credentials/components/EnvironmentSection'
import { RunArtifactFields } from '@/features/runs/components/RunArtifactFields'
import { OwnedRuntime } from '@/features/system/components/OwnedRuntime'
import { errorMessage } from '@/lib/format'
import { CommandInput } from '@/shared/components/CommandInput'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { PrepareField } from '@/shared/components/PrepareField'
import { RuntimeFieldset } from '@/shared/components/RuntimeFieldset'
import { envVarSchema } from '@/shared/env'
import { imageProblem, runtimeFieldsShape, type RunArtifactRef } from '@/shared/workloadForm'
import { buildYAML, defaultForm, type FormState } from '../editor'
import { useStartTensorBoard } from '../hooks'

interface StartTensorBoardFormProps {
  /** The run's artifact to show, filled in to start with. */
  source?: RunArtifactRef
  onClose: () => void
}

const formSchema = (runtime: string) => z.object({
  name: z.string().trim().min(1, 'Name is required.'),
  env: z.array(envVarSchema),
  pipeline: z.string().min(1, 'Pipeline is required.'),
  run: z.string().min(1),
  step: z.string().min(1, 'Step is required.'),
  artifact: z.string().min(1, 'Artifact is required.'),
  prepare: z.string(),
  command: z.string().trim().min(1, 'Command is required.'),
  ...runtimeFieldsShape,
}).superRefine((values, context) => {
  const image = imageProblem(values.image, runtime)
  if (image) context.addIssue({ code: 'custom', path: ['image'], message: image })
})

export function StartTensorBoardForm(props: StartTensorBoardFormProps) {
  return (
    <OwnedRuntime>
      {(runtime, namespace) => <RuntimeForm {...props} runtime={runtime} namespace={namespace} />}
    </OwnedRuntime>
  )
}

function RuntimeForm({ source, onClose, runtime, namespace }: StartTensorBoardFormProps & { runtime: string; namespace?: string }) {
  const { mutateAsync: start, isPending: starting } = useStartTensorBoard()
  const [tab, setTab] = useState<'form' | 'yaml'>('form')
  const [defaultValues] = useState<FormState>(() => {
    const values = { ...defaultForm(runtime), ...source, name: source?.pipeline ?? '' }
    return namespace ? { ...values, k8sNamespace: namespace } : values
  })
  const [yaml, setYaml] = useState(() => buildYAML(defaultValues, runtime))
  const [error, setError] = useState('')
  const {
    control,
    setValue,
    getValues,
    handleSubmit,
    formState: { errors, isSubmitted },
  } = useForm<FormState>({ resolver: zodResolver(formSchema(runtime)), defaultValues })
  const form = useWatch({ control, defaultValue: defaultValues }) as FormState

  function setFields(changes: Partial<FormState>) {
    // Write only changed fields, never replay a stale form copy.
    for (const [field, fieldValue] of Object.entries(changes) as [keyof FormState, FormState[keyof FormState]][]) {
      // After a failed submit, re-check as the user edits.
      setValue(field, fieldValue, { shouldDirty: true, shouldValidate: isSubmitted })
    }
    setYaml(buildYAML(getValues(), runtime))
  }

  async function submit(payload: string) {
    setError('')
    if (!payload.trim()) { setError('YAML is required.'); return }
    try {
      await start(payload)
      onClose()
    } catch (e: unknown) {
      setError(errorMessage(e))
    }
  }

  return (
    <>
      <Tabs
        value={tab}
        onValueChange={value => {
          if (value === 'yaml') setYaml(buildYAML(form, runtime))
          setTab(value as 'form' | 'yaml')
        }}
      >
        <TabsList>
          <TabsTrigger value="form">Form</TabsTrigger>
          <TabsTrigger value="yaml">YAML</TabsTrigger>
        </TabsList>
      </Tabs>

      <form
        className="contents"
        onSubmit={tab === 'form'
          ? handleSubmit(values => submit(buildYAML(values, runtime)))
          : event => { event.preventDefault(); void submit(yaml) }}
        noValidate
      >
        {tab === 'form' ? (
          <>
            <DataBodyTemplate.Group layout="stacked" title="TensorBoard">
              <FormField label="Name" htmlFor="tensorboard-name" error={errors.name?.message}>
                <Input
                  id="tensorboard-name"
                  className="h-8 text-sm"
                  value={form.name}
                  onChange={e => setFields({ name: e.target.value })}
                  placeholder="my-training"
                  aria-invalid={!!errors.name}
                />
              </FormField>
            </DataBodyTemplate.Group>

            <DataBodyTemplate.Group layout="stacked" title="Logs">
              <RunArtifactFields
                idPrefix="tensorboard"
                value={form}
                errors={errors}
                runHelp="latest is the newest successful run at the time you start it. Later runs do not change it."
                onChange={setFields}
              />
            </DataBodyTemplate.Group>

            <DataBodyTemplate.Group layout="stacked" title="Runtime">
              <RuntimeFieldset idPrefix="tensorboard" runtime={runtime} value={form} imageError={errors.image?.message} onChange={setFields} />
              <PrepareField id="tensorboard-prepare" value={form.prepare} onChange={prepare => setFields({ prepare })} />
              <FormField label="Command" htmlFor="tensorboard-command" error={errors.command?.message}>
                <CommandInput
                  value={form.command}
                  onChange={command => setFields({ command })}
                  note={<>
                    <code>$PIPER_LOG_DIR</code> is the folder with the files of the artifact selected above, and <code>$PIPER_SERVICE_PORT</code> the port Piper chose.
                  </>}
                />
              </FormField>
            </DataBodyTemplate.Group>

            <EnvironmentSection items={form.env} errors={errors.env} onChange={env => setFields({ env })} />
          </>
        ) : (
          <DataBodyTemplate.Group layout="stacked" title="YAML">
            <YamlMirror className="bg-background" rows={20} value={yaml} onChange={e => setYaml(e.target.value)} />
          </DataBodyTemplate.Group>
        )}

        <FormSubmitBar verb="Start" noun="TensorBoard" pending={starting} error={error} onCancel={onClose} />
      </form>
    </>
  )
}
