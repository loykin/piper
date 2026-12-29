// runs feature — picks an artifact of a successful run, for a form that starts something over it
import { useMemo } from 'react'
import { FormField, Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from '@loykin/designkit'
import { useRunArtifacts, useRuns } from '@/features/runs/hooks'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import type { RunArtifactRef } from '@/shared/workloadForm'

export function RunArtifactFields({ idPrefix, value, errors, runHelp, onChange }: {
  idPrefix: string
  value: RunArtifactRef
  errors: Partial<Record<keyof RunArtifactRef, { message?: string }>>
  runHelp: string
  /** A choice clears the ones that depend on it, in the same call. */
  onChange: (changes: Partial<RunArtifactRef>) => void
}) {
  const { data: allRuns } = useRuns({ status: 'success' })

  // Stable array identities: the form renders on every keystroke, and Select
  // registers its options again for a new array, even one with the same
  // content, which can put the trigger back to its placeholder while the
  // form's value is still right.
  const pipelines = useMemo(
    () => Array.from(new Set((allRuns ?? []).map(r => r.pipeline_name))).sort(),
    [allRuns],
  )
  const runIDs = useMemo(
    () => (allRuns ?? []).filter(r => r.pipeline_name === value.pipeline).map(r => r.id),
    [allRuns, value.pipeline],
  )
  const selectedRunID = value.pipeline
    ? (value.run === 'latest' ? runIDs[0] : value.run)
    : undefined
  const artifactsQuery = useRunArtifacts(selectedRunID ?? '')
  const artifacts = selectedRunID ? artifactsQuery.data : undefined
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
          <Select value={value.pipeline || null} onValueChange={v => onChange({ pipeline: v ?? '', run: 'latest', step: '', artifact: '' })}>
            <SelectTrigger id={`${idPrefix}-pipeline`} size="sm" className="h-8 text-sm"><SelectValue placeholder="— select pipeline —" /></SelectTrigger>
            <SelectContent>
              {pipelines.map(p => <SelectItem key={p} value={p}>{p}</SelectItem>)}
            </SelectContent>
          </Select>
        </FormField>
        <FormField label="Run" htmlFor={`${idPrefix}-run`} helperText={runHelp}>
          <Select value={value.run} onValueChange={v => onChange({ run: v ?? '', step: '', artifact: '' })} disabled={!value.pipeline}>
            <SelectTrigger id={`${idPrefix}-run`} size="sm" className="h-8 text-sm"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="latest">latest</SelectItem>
              {runIDs.map(id => <SelectItem key={id} value={id}>{id}</SelectItem>)}
            </SelectContent>
          </Select>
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
