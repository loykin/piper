// runs feature — picks an artifact of a successful run, for a form that starts something over it
import { useMemo } from 'react'
import { FormField, Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from '@loykin/designkit'
import { useRunArtifacts, useRunPipelines, useRuns } from '@/features/runs/hooks'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import type { RunArtifactRef } from '@/shared/workloadForm'
import type { ListQuery } from '@/lib/api'
import { ResourcePicker } from '@/shared/components/ResourcePicker'

export function RunArtifactFields({ idPrefix, value, errors, runHelp, onChange }: {
  idPrefix: string
  value: RunArtifactRef
  errors: Partial<Record<keyof RunArtifactRef, { message?: string }>>
  runHelp: string
  /** A choice clears the ones that depend on it, in the same call. */
  onChange: (changes: Partial<RunArtifactRef>) => void
}) {
  const latest = useRuns({ status: 'success', pipeline_name: value.pipeline, limit: 1 }).data?.items[0]
  const selectedRunID = !value.pipeline ? undefined : value.run !== 'latest' ? value.run : latest?.pipeline_name === value.pipeline ? latest.id : undefined
  const artifactsQuery = useRunArtifacts(selectedRunID ?? '')
  const artifacts = selectedRunID ? artifactsQuery.data : undefined
  // Stable array identities: the form renders on every keystroke, and Select
  // registers its options again for a new array, even one with the same
  // content, which can put the trigger back to its placeholder while the
  // form's value is still right.
  const steps = useMemo(() => artifacts?.map(sa => sa.step) ?? [], [artifacts])
  const artifactNames = useMemo(
    () => artifacts?.find(sa => sa.step === value.step)?.artifacts.map(a => a.name) ?? [],
    [artifacts, value.step],
  )

  return (
    <>
      {selectedRunID && artifactsQuery.error ? (
        <QueryErrorNotice message="Failed to load run artifacts" error={artifactsQuery.error} onRetry={() => void artifactsQuery.refetch()} />
      ) : null}
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <FormField label="Pipeline" htmlFor={`${idPrefix}-pipeline`} error={errors.pipeline?.message}>
          <ResourcePicker
            id={`${idPrefix}-pipeline`}
            noun="pipelines with a successful run"
            useRows={useSuccessfulPipelines}
            choice={({ name }) => ({ value: name, label: name })}
            value={value.pipeline}
            onChange={pipeline => onChange({ pipeline, run: 'latest', step: '', artifact: '' })}
            placeholder="— select pipeline —"
          />
        </FormField>
        <FormField label="Run" htmlFor={`${idPrefix}-run`} helperText={runHelp}>
          <RunPicker key={value.pipeline} id={`${idPrefix}-run`} pipeline={value.pipeline} value={value.run} onChange={run => onChange({ run, step: '', artifact: '' })} />
        </FormField>
      </div>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <FormField label="Step" htmlFor={`${idPrefix}-step`} error={errors.step?.message}>
          <Select value={value.step || null} onValueChange={v => onChange({ step: v ?? '', artifact: '' })} disabled={steps.length === 0}>
            <SelectTrigger id={`${idPrefix}-step`} size="sm" className="h-8 text-sm"><SelectValue placeholder="— select step —" /></SelectTrigger>
            <SelectContent>
              {steps.map(s => <SelectItem key={s} value={s}>{s}</SelectItem>)}
            </SelectContent>
          </Select>
        </FormField>
        <FormField label="Artifact" htmlFor={`${idPrefix}-artifact`} error={errors.artifact?.message}>
          <Select value={value.artifact || null} onValueChange={v => onChange({ artifact: v ?? '' })} disabled={artifactNames.length === 0}>
            <SelectTrigger id={`${idPrefix}-artifact`} size="sm" className="h-8 text-sm"><SelectValue placeholder="— select artifact —" /></SelectTrigger>
            <SelectContent>
              {artifactNames.map(a => <SelectItem key={a} value={a}>{a}</SelectItem>)}
            </SelectContent>
          </Select>
        </FormField>
      </div>
    </>
  )
}

const useSuccessfulPipelines = (query: ListQuery) => useRunPipelines({ ...query, status: 'success' })

function RunPicker({ id, pipeline, value, onChange }: { id: string; pipeline: string; value: string; onChange: (run: string) => void }) {
  const useSuccessfulRuns = (query: ListQuery) => useRuns({ ...query, status: 'success', pipeline_name: pipeline })
  return (
    <ResourcePicker
      id={id}
      noun="successful runs"
      useRows={useSuccessfulRuns}
      choice={run => ({ value: run.id, label: run.name ? `${run.id} · ${run.name}` : run.id })}
      fixed={[{ value: 'latest', label: 'latest' }]}
      value={value}
      onChange={onChange}
      disabled={!pipeline}
    />
  )
}
