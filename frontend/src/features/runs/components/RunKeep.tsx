import { Pin, PinOff } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { useCan } from '@/features/projects/access'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { useKeepRun } from '../hooks'
import { retentionText } from '../retention'
import type { Run, RunRetention } from '../types'

/** Whether retention may delete the run, and the way to change it. */
export function KeepButton({ run }: { run: Pick<Run, 'id' | 'keep' | 'deletion'> }) {
  const can = useCan()
  const keep = useKeepRun()
  if (!can('PATCH /runs/{id}')) return run.keep ? <Pin role="img" aria-label="Kept" className="size-3.5" /> : null
  return (
    <>
      <IconButton icon={run.keep ? <PinOff /> : <Pin />} label={run.keep ? 'Stop Keeping' : 'Keep'}
        hint={run.keep ? 'let the retention of the project delete it when it is due' : 'the retention of the project never deletes it'}
        disabled={keep.isPending || run.deletion === 'run'}
        onClick={event => { event.stopPropagation(); keep.mutate({ id: run.id, keep: !run.keep }) }} />
      <MutationErrors of={[keep]} />
    </>
  )
}

/** Keep, and what becomes of the run. */
export function RunKeep({ run }: { run: Pick<Run, 'id' | 'keep' | 'deletion'> & { retention: RunRetention } }) {
  return (
    <span className="flex flex-wrap items-center gap-1.5">
      <KeepButton run={run} />
      {run.keep && 'Marked Keep.'} {retentionText(run.retention)}
    </span>
  )
}
