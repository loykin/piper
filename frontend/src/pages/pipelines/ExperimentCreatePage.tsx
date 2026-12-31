import { useNavigate } from '@/lib/router'
import { useMemo, useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import {
  DataBodyTemplate,
  FormField,
  PageTopBar,
} from '@loykin/designkit'
import { Input } from '@/components/ui/input'
import { TrialsEditor } from '@/features/pipelines/components/TrialsEditor'
import { usePipeline, usePipelines } from '@/features/pipelines/hooks'
import { templateParams } from '@/features/pipelines/params'
import { newTrials, parseTrials, type TrialsDraft } from '@/features/pipelines/trials'
import { useCreateSweep } from '@/features/runs/hooks'
import { useProjectId } from '@/features/projects/context'
import { errorMessage } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { createCopy } from '@/lib/copy'
import { ResourcePicker } from '@/shared/components/ResourcePicker'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import type { PipelineTemplate } from '@/features/pipelines/types'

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

const versionName = (version: PipelineTemplate) => `${version.name} v${version.version}`

export default function ExperimentCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()
  const noPipelines = usePipelines({ limit: 1 }).data?.total === 0
  const createSweep = useCreateSweep()
  const [submitError, setSubmitError] = useState('')
  const listPath = `/projects/${projectId}/experiments`
  const { control, register, handleSubmit, setValue, resetField, formState: { errors } } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { experiment: '', pipelineId: '', trials: null },
  })
  const pipelineId = useWatch({ control, name: 'pipelineId' })
  const selectedQuery = usePipeline(pipelineId)
  const selected = selectedQuery.data
  const params = useMemo(() => selected ? templateParams(selected.yaml ?? '') : [], [selected])

  function choosePipeline(id: string) {
    setValue('pipelineId', id, { shouldValidate: true })
    resetField('trials', { defaultValue: id ? newTrials() : null })
  }

  async function submit(values: Values) {
    setSubmitError('')
    if (!selected || !values.trials) {
      setSubmitError('The selected pipeline is no longer available.')
      return
    }
    try {
      await createSweep.mutateAsync({
        templateId: selected.id,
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
                <ResourcePicker
                  id="sweep-pipeline"
                  noun="pipelines"
                  useRows={usePipelines}
                  choice={row => ({ value: row.id, label: versionName(row) })}
                  value={field.value}
                  label={selected && versionName(selected)}
                  onChange={choosePipeline}
                  placeholder="Select a pipeline"
                  aria-invalid={!!errors.pipelineId}
                />
              )}
            />
          </FormField>
          <Controller
            name="trials"
            control={control}
            render={({ field, fieldState }) => (
              <FormField label="Trial Parameters" htmlFor="sweep-trials" error={field.value?.error || fieldState.error?.message}>
                {selectedQuery.isError && <QueryErrorNotice message="Failed to load the pipeline" error={selectedQuery.error} onRetry={() => void selectedQuery.refetch()} />}
                {field.value && selected
                  ? <TrialsEditor key={pipelineId} params={params} value={field.value} onChange={field.onChange} />
                  : !selectedQuery.isError && <p className="text-sm text-muted-foreground">{pipelineId ? 'Loading its parameters…' : 'Select a pipeline to see its parameters.'}</p>}
              </FormField>
            )}
          />
          <FormSubmitBar
            verb="Create"
            noun="Sweep"
            pending={createSweep.isPending}
            error={submitError || undefined}
            disabled={noPipelines}
            onCancel={() => void navigate(listPath)}
          />
        </form>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
