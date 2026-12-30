import { useState } from 'react'
import { Pencil } from 'lucide-react'
import { FormField } from '@loykin/designkit'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { useCan } from '@/features/projects/access'
import { errorMessage } from '@/lib/format'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'
import { useRenameRun } from '../hooks'
import type { Run } from '../types'

/** A run's name, and the way to change it. */
export function RunName({ run }: { run: Pick<Run, 'id' | 'name'> }) {
  const can = useCan()
  const [open, setOpen] = useState(false)
  return (
    <span className="flex min-w-0 items-center gap-2">
      <span className="wrap-anywhere">{run.name || '—'}</span>
      {can('PATCH /runs/{id}') && <IconButton icon={<Pencil />} label="Rename Run" onClick={() => setOpen(true)} />}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-md">
          <RenameBody run={run} onClose={() => setOpen(false)} />
        </DialogContent>
      </Dialog>
    </span>
  )
}

function RenameBody({ run, onClose }: { run: Pick<Run, 'id' | 'name'>; onClose: () => void }) {
  const rename = useRenameRun()
  const [name, setName] = useState(run.name ?? '')
  function save() {
    if (!rename.isPending) rename.mutate({ id: run.id, name }, { onSuccess: onClose })
  }
  return (
    <>
      <DialogHeader>
        <DialogTitle>Rename Run</DialogTitle>
        <DialogDescription>Several runs can have the same name. Leave it empty to remove the name.</DialogDescription>
      </DialogHeader>
      <form onSubmit={event => { event.preventDefault(); save() }}>
        <FormField label="Run Name" htmlFor="run-name" error={rename.error ? errorMessage(rename.error) : undefined}>
          <Input id="run-name" value={name} onChange={event => setName(event.target.value)} />
        </FormField>
      </form>
      <DialogSubmitFooter verb="Save" noun="Name" pending={rename.isPending} onCancel={onClose} onSubmit={save} />
    </>
  )
}
