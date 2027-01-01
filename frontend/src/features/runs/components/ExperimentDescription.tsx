import { useState } from 'react'
import { FormField } from '@loykin/designkit'
import { Pencil, Plus } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { IconButton } from '@/components/ui/icon-button'
import { Textarea } from '@/components/ui/textarea'
import { errorMessage } from '@/lib/format'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'
import { useSaveExperimentCharts } from '../hooks'
import type { ExperimentCharts } from '../types'

export function DescriptionText({ text }: { text: string }) {
  return <p className="max-w-3xl min-w-0 text-sm break-words whitespace-pre-wrap">{text}</p>
}

/** What people wrote about the experiment, and a way to change it that leaves the charts as they are. */
export function ExperimentDescription({ experiment, page, canEdit }: {
  experiment: string
  /** What is stored, or null for nothing. */
  page: ExperimentCharts | null
  canEdit: boolean
}) {
  /** With the page it was made from: what somebody else saves meanwhile is not replaced unseen. */
  const [draft, setDraft] = useState<{ text: string; from: ExperimentCharts | null }>()
  const save = useSaveExperimentCharts(experiment)
  const close = () => { save.reset(); setDraft(undefined) }
  const edit = () => setDraft({ text: page?.description ?? '', from: page })
  return (
    <>
      {page?.description ? (
        <div className="flex items-start gap-2">
          <DescriptionText text={page.description} />
          {canEdit && <IconButton icon={<Pencil />} label="Edit Description" onClick={edit} />}
        </div>
      ) : canEdit && (
        <div><Button size="sm" variant="ghost" onClick={edit}><Plus />Add Description</Button></div>
      )}
      <Dialog open={draft !== undefined} onOpenChange={open => { if (!open) close() }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Experiment Description</DialogTitle>
            <DialogDescription>Everybody in the project sees it on the page of {experiment}.</DialogDescription>
          </DialogHeader>
          <FormField label="Description" htmlFor="experiment-description" error={save.isError ? errorMessage(save.error) : undefined}>
            <Textarea id="experiment-description" rows={8} maxLength={5000} value={draft?.text ?? ''} onChange={event => setDraft(draft && { ...draft, text: event.target.value })} />
          </FormField>
          <DialogSubmitFooter verb="Save" noun="description" pending={save.isPending} onCancel={close}
            onSubmit={() => save.mutate({ description: draft?.text, charts: draft?.from?.charts, revision: draft?.from?.revision }, { onSuccess: close })} />
        </DialogContent>
      </Dialog>
    </>
  )
}
