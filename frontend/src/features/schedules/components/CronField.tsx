import type { ReactNode } from 'react'
import { FormField } from '@loykin/designkit'
import { ApiError } from '@/lib/api'
import { fmtDate, fmtDateUTC } from '@/lib/format'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { CRON_TIMEZONE_HINT } from '../cronTimezone'
import { useCronNextRuns } from '../hooks'

/**
 * The form field around every cron expression input: `cron` is the expression
 * entered so far. Below the input it shows when the server would fire it next,
 * and the server's refusal of an invalid one as the field's error, before the
 * form is submitted.
 */
export function CronField({ label, htmlFor, cron, error, children }: {
  label: string
  htmlFor: string
  cron: string
  error?: string
  children: ReactNode
}) {
  const preview = useCronNextRuns(cron)
  const refused = preview.error instanceof ApiError && preview.error.status === 400
  return (
    <div className="space-y-2">
      <FormField label={label} htmlFor={htmlFor} error={error ?? (refused ? preview.error?.message : undefined)} helperText={CRON_TIMEZONE_HINT}>
        {children}
      </FormField>
      {preview.error && !refused && (
        <QueryErrorNotice message="Failed to load the next runs" error={preview.error} onRetry={() => void preview.refetch()} />
      )}
      {preview.data && (
        <div className="text-xs">
          <p id={`${htmlFor}-next-runs`} className="text-muted-foreground">Next runs, in your local time and UTC</p>
          <ol aria-labelledby={`${htmlFor}-next-runs`} className="mt-1 space-y-0.5 tabular-nums">
            {preview.data.next_runs.map(at => (
              <li key={at} className="flex flex-wrap gap-x-3">
                <span>{fmtDate(at)}</span>
                <span className="text-muted-foreground">{fmtDateUTC(at)}</span>
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  )
}
