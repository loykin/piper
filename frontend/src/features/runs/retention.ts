import { fmtDay } from '@/lib/format'
import type { Run, RunRetention } from './types'

/** What became of a run's files, when they are not there any more. */
export function filesDeletedText(run: Pick<Run, 'deletion' | 'files_deleted_at'>): string | undefined {
  if (!run.deletion) return undefined
  return run.files_deleted_at
    ? `Files and logs were deleted on ${fmtDay(run.files_deleted_at)} by the project's retention.`
    : 'Files and logs are being deleted.'
}

const HELD: Record<NonNullable<RunRetention['held_by']>, string> = {
  keep: 'Never deleted.',
  in_use: 'Not deleted while a service or a TensorBoard uses it.',
  newest: 'Not deleted while it is the newest success of its pipeline.',
}

/** What becomes of a run, or nothing when no period holds for it. */
export function retentionText({ files_at, run_at, held_by }: RunRetention): string | undefined {
  if (held_by) return HELD[held_by]
  const parts = [files_at && `Files are deleted on ${fmtDay(files_at)}.`, run_at && `The run is deleted on ${fmtDay(run_at)}.`].filter(Boolean)
  return parts.join(' ') || undefined
}
