import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm } from 'react-hook-form'
import { z } from 'zod'
import { FormField } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Link } from '@/lib/router'
import { errorMessage } from '@/lib/format'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'
import { useProjectId } from '@/features/projects/context'
import { useBackfillSchedule } from '../hooks'
import { localInputToISO, toLocalInput } from '../localTime'
import type { Schedule } from '../types'

const DAY_MS = 24 * 60 * 60 * 1000

const backfillSchema = z.object({
  from: z.string(),
  to: z.string(),
}).superRefine((values, ctx) => {
  const from = localInputToISO(values.from)
  const to = localInputToISO(values.to)
  if (!from) ctx.addIssue({ code: 'custom', path: ['from'], message: 'Start time is required.' })
  if (!to) ctx.addIssue({ code: 'custom', path: ['to'], message: 'End time is required.' })
  if (from && to && to < from) ctx.addIssue({ code: 'custom', path: ['to'], message: 'End time must not be before the start time.' })
})

type BackfillValues = z.infer<typeof backfillSchema>

/**
 * Backfill of a cron schedule: one run for every time its cron expression
 * fires between two times (POST /schedules/{id}/backfill). Opened from the
 * schedule list, panel and detail page; a non-cron schedule never opens it.
 */
export function BackfillScheduleDialog({ schedule, onClose }: {
  schedule: Schedule | null
  onClose: () => void
}) {
  return (
    <Dialog open={!!schedule} onOpenChange={next => { if (!next) onClose() }}>
      <DialogContent className="max-w-md">
        {schedule && <BackfillBody key={schedule.id} schedule={schedule} onClose={onClose} />}
      </DialogContent>
    </Dialog>
  )
}

function BackfillBody({ schedule, onClose }: { schedule: Schedule; onClose: () => void }) {
  const projectId = useProjectId()
  const backfill = useBackfillSchedule()
  const [submitError, setSubmitError] = useState('')
  const [created, setCreated] = useState<number | null>(null)
  // The last day, a common backfill; RHF reads defaultValues once.
  const [now] = useState(() => new Date())
  const { register, handleSubmit, formState: { errors } } = useForm<BackfillValues>({
    resolver: zodResolver(backfillSchema),
    defaultValues: { from: toLocalInput(new Date(now.getTime() - DAY_MS)), to: toLocalInput(now) },
  })

  async function submit(values: BackfillValues) {
    setSubmitError('')
    try {
      const result = await backfill.mutateAsync({
        id: schedule.id,
        from: localInputToISO(values.from),
        to: localInputToISO(values.to),
      })
      setCreated(result.run_ids.length)
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  if (created !== null) {
    return (
      <>
        <DialogHeader>
          <DialogTitle>Backfill Schedule</DialogTitle>
        </DialogHeader>
        <p className="text-sm" role="status">
          {created === 0
            ? 'The cron expression does not fire in this range. No runs were created.'
            : `Created ${created} run${created === 1 ? '' : 's'} for "${schedule.name}".`}
        </p>
        {created > 0 && (
          <Link
            to={`/projects/${projectId}/schedules/${encodeURIComponent(schedule.id)}`}
            className="text-sm text-primary hover:underline"
            onClick={onClose}
          >
            View Schedule Runs →
          </Link>
        )}
        <DialogFooter>
          <Button onClick={onClose}>Close</Button>
        </DialogFooter>
      </>
    )
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Backfill Schedule</DialogTitle>
        <DialogDescription>
          Creates one run of "{schedule.name}" for every time its cron expression
          ({schedule.cron_expr}, evaluated in UTC) fires between the two times, both
          included, up to 1000 runs.
        </DialogDescription>
      </DialogHeader>
      <form className="space-y-3" noValidate onSubmit={handleSubmit(submit)}>
        <FormField label="From" htmlFor="backfill-from" error={errors.from?.message} helperText="Your local time.">
          <Input id="backfill-from" type="datetime-local" className="h-8 text-sm" aria-invalid={!!errors.from} {...register('from')} />
        </FormField>
        <FormField label="To" htmlFor="backfill-to" error={errors.to?.message} helperText="Your local time.">
          <Input id="backfill-to" type="datetime-local" className="h-8 text-sm" aria-invalid={!!errors.to} {...register('to')} />
        </FormField>
        {submitError && <p className="text-sm text-destructive">{submitError}</p>}
      </form>
      <DialogSubmitFooter
        verb="Create"
        noun="Runs"
        pending={backfill.isPending}
        onCancel={onClose}
        onSubmit={() => void handleSubmit(submit)()}
      />
    </>
  )
}
