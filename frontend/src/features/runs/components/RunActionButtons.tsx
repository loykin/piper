import { RefreshCw, RotateCcw } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { toneAction } from '@/shared/status'
import { isRunLive } from '../status'
import type { Run } from '../types'

interface RunActionProps {
  run: Pick<Run, 'status'>
  pending?: boolean
  onClick: () => void
}

export function RetryButton({ run, pending, onClick }: RunActionProps) {
  const failed = run.status === 'failed'
  return (
    <IconButton icon={<RefreshCw />} label="Retry"
      hint={failed ? 'continue this run from where it failed' : 'only for a failed run'}
      disabled={!failed || pending}
      onClick={onClick}
      className={toneAction.warning} />
  )
}

export function RerunButton({ run, pending, onClick }: RunActionProps) {
  const live = isRunLive(run.status)
  return (
    <IconButton icon={<RotateCcw />} label="Rerun"
      hint={live ? 'when this run has ended' : 'start a new run from the beginning'}
      disabled={live || pending}
      onClick={onClick}
      className={toneAction.info} />
  )
}
