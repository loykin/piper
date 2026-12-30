import { useNavigate } from '@/lib/router'
import { useMemo, useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import {
  DataBodyTemplate,
  FormField,
  PageTopBar,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@loykin/designkit'
import { Input } from '@/components/ui/input'
import { TrialsEditor } from '@/features/pipelines/components/TrialsEditor'
import { usePipelines } from '@/features/pipelines/hooks'
import { templateParams } from '@/features/pipelines/params'
import { newTrials, parseTrials, type TrialsDraft } from '@/features/pipelines/trials'
import { useCreateSweep } from '@/features/runs/hooks'
import { useProjectId } from '@/features/projects/context'
import { errorMessage } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { createCopy } from '@/lib/copy'

const schema = z.object({
  experiment: z.string().trim().min(1, 'Experiment name is required.'),
  pipelineId: z.string().min(1, 'Select a pipeline.'),
  trials: z.custom<TrialsDraft | null>().superRefine((draft, ctx) => {
    if (!draft) return
    if (draft.error) ctx.addIssue({ code: 'custom', message: draft.error })
    else if (draft.unfilled) {
      ctx.addIssue({ code: 'custom', message: 'The value lists are not in the table yet: press Fill Table in Value Lists, or clear them.' })
    }
    else if (parseTrials(draft.json).every(trial => Object.keys(trial.params).length === 0)) {
      ctx.addIssue({ code: 'custom', message: 'Give at least one run a parameter value.' })
    }
  }),
})

type Values = z.infer<typeof schema>

export default function ExperimentCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()
  const pipelinesQuery = usePipelines()
  const createSweep = useCreateSweep()
  const [submitError, setSubmitError] = useState('')
  const pipelines = useMemo(() => pipelinesQuery.data ?? [], [pipelinesQuery.data])
  const items = useMemo(() => pipelines.map(pipeline => ({ value: pipeline.id, label: `${pipeline.name} v${pipeline.version}` })), [pipelines])
  const listPath = `/projects/${projectId}/experiments`
  const { control, register, handleSubmit, setValue, resetField, formState: { errors } } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { experiment: '', pipelineId: '', trials: null },
  })
  const pipelineId = useWatch({ control, name: 'pipelineId' })
  const selected = pipelines.find(pipeline => pipeline.id === pipelineId)
  const params = useMemo(() => selected ? templateParams(selected.yaml) : [], [selected])

  function choosePipeline(id: string) {
    const pipeline = pipelines.find(item => item.id === id)
    setValue('pipelineId', id, { shouldValidate: true })
    resetField('trials', { defaultValue: pipeline ? newTrials() : null })
  }

  async function submit(values: Values) {
    setSubmitError('')
    const pipeline = pipelines.find(item => item.id === values.pipelineId)
    if (!pipeline || !values.trials) {
      setSubmitError('The selected pipeline is no longer available.')
      return
    }
    try {
      await createSweep.mutateAsync({
        templateId: pipeline.id,
        experiment: values.experiment.trim(),
        runs: parseTrials(values.trials.json),
      })
      void navigate(listPath)
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[createCopy('Sweep').crumb]} />} />}
      title={createCopy('Sweep').title}
      description="Run one saved pipeline with multiple parameter sets under a shared experiment name."
    >
      <DataBodyTemplate.Group layout="stacked" title="Sweep">
        <form className="space-y-3" onSubmit={event => void handleSubmit(submit)(event)}>
          <FormField label="Experiment Name" htmlFor="experiment-name" error={errors.experiment?.message}>
            <Input id="experiment-name" placeholder="learning-rate-search" aria-invalid={!!errors.experiment} {...register('experiment')} />
          </FormField>
          <FormField label="Pipeline" htmlFor="sweep-pipeline" error={errors.pipelineId?.message}>
            <Controller
              name="pipelineId"
              control={control}
              render={({ field }) => (
                <Select items={items} value={field.value || null} onValueChange={value => choosePipeline(value ?? '')}>
                  <SelectTrigger id="sweep-pipeline" aria-invalid={!!errors.pipelineId}><SelectValue placeholder={pipelinesQuery.isPending ? 'Loading pipelines…' : 'Select a pipeline'} /></SelectTrigger>
                  <SelectContent>{pipelines.map(pipeline => <SelectItem key={pipeline.id} value={pipeline.id}>{pipeline.name} v{pipeline.version}</SelectItem>)}</SelectContent>
                </Select>
              )}
            />
          </FormField>
          <Controller
            name="trials"
            control={control}
            render={({ field, fieldState }) => (
              <FormField label="Trial Parameters" htmlFor="sweep-trials" error={field.value?.error || fieldState.error?.message}>
                {field.value
                  ? <TrialsEditor key={pipelineId} params={params} value={field.value} onChange={field.onChange} />
                  : <p className="text-sm text-muted-foreground">Select a pipeline to see its parameters.</p>}
              </FormField>
            )}
          />
          <FormSubmitBar
            verb="Create"
            noun="Sweep"
            pending={createSweep.isPending}
            error={submitError || (pipelinesQuery.isError ? 'Failed to load pipelines.' : undefined)}
            disabled={pipelinesQuery.isPending || pipelines.length === 0}
            onCancel={() => void navigate(listPath)}
          />
        </form>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
