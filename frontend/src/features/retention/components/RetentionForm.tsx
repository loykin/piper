import { useState } from 'react'
import { FormField, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/format'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useRetentionPreview, useSaveRetention } from '../hooks'
import { deletesSomething, draftOfRetention, previewText, readDraft, secondsText, type PeriodDraft, type PeriodMode } from '../periods'
import type { Retention } from '../types'

function PeriodField({ id, label, help, error, installation, value, onChange }: {
  id: string
  label: string
  help: string
  error?: string
  installation: number
  value: PeriodDraft
  onChange: (value: PeriodDraft) => void
}) {
  const modes: { value: PeriodMode; label: string }[] = [
    { value: 'installation', label: `Follow the installation (${secondsText(installation)})` },
    { value: 'never', label: 'Never' },
    { value: 'days', label: 'After a number of days' },
  ]
  return (
    <FormField label={label} htmlFor={id} error={error} helperText={help}>
      <div className="flex flex-wrap items-center gap-2">
        <Select items={modes} value={value.mode} onValueChange={mode => onChange({ mode: mode as PeriodMode, days: value.days || '90' })}>
          <SelectTrigger id={id} className="w-72 text-sm"><SelectValue /></SelectTrigger>
          <SelectContent>{modes.map(mode => <SelectItem key={mode.value} value={mode.value}>{mode.label}</SelectItem>)}</SelectContent>
        </Select>
        {value.mode === 'days' && (
          <Input type="number" min={1} step={1} aria-label={`${label} Days`} aria-invalid={!!error} className="w-28 text-sm"
            value={value.days} onChange={event => onChange({ mode: 'days', days: event.target.value })} />
        )}
      </div>
    </FormField>
  )
}

/** Sets the periods of the project. What they delete is shown first, and asked for when it is anything. */
export function RetentionForm({ retention }: { retention: Retention }) {
  const [draft, setDraft] = useState(() => draftOfRetention(retention))
  const [confirming, setConfirming] = useState(false)
  const save = useSaveRetention()
  const { periods, errors } = readDraft(draft)
  const preview = useRetentionPreview(periods)
  const changed = !periods || periods.files_days !== retention.files_days || periods.run_days !== retention.run_days

  function change(part: Partial<typeof draft>) {
    save.reset()
    setDraft(current => ({ ...current, ...part }))
  }
  function submit() {
    if (!periods || !preview.data || save.isPending) return
    if (deletesSomething(preview.data)) setConfirming(true)
    else save.mutate(periods)
  }
  return (
    <form className="space-y-3" noValidate onSubmit={event => { event.preventDefault(); submit() }}>
      <PeriodField id="retention-files" label="Delete Files" installation={retention.installation.files_seconds}
        help="The files and logs of a run, counted from its end. Its parameters and metrics stay, so experiments can still be compared."
        error={errors.files} value={draft.files} onChange={files => change({ files })} />
      <PeriodField id="retention-runs" label="Delete Runs" installation={retention.installation.run_seconds}
        help="All of a run: its files, logs, parameters and metrics."
        error={errors.runs} value={draft.runs} onChange={runs => change({ runs })} />
      {preview.isError && <QueryErrorNotice message="Failed to count what would be deleted" error={preview.error} onRetry={() => void preview.refetch()} />}
      {periods && !preview.isError && <p role="status" className="text-sm">{preview.data ? previewText(preview.data) : 'Counting…'}</p>}
      <FormSubmitBar verb="Save" noun="Retention" pending={save.isPending} disabled={!changed || !preview.data || !periods}
        onCancel={() => change(draftOfRetention(retention))}
        error={save.error && !confirming ? errorMessage(save.error) : undefined} />
      <ConfirmDialog open={confirming} onCancel={() => setConfirming(false)} verb="Apply" noun="retention"
        description={<>{preview.data && previewText(preview.data)} A pass runs every hour. What it deletes cannot be brought back.</>}
        error={save.error ? errorMessage(save.error) : undefined} pending={save.isPending}
        onConfirm={() => { if (periods) save.mutate(periods, { onSuccess: () => setConfirming(false) }) }} />
    </form>
  )
}
