// What every history of a long-running workload shares — notebook server
// runs and service deployments — and the columns that show it. The wire
// shape is the spec's HistoryEntry (internal/history on the server).
import type { DataGridColumnDef } from '@loykin/gridkit'
import StatusBadge from '@/shared/components/StatusBadge'
import { fmtDate, fmtDuration } from '@/lib/format'

/**
 * One ended instance. `status` is how it ended; `reason` is the failure
 * message for `failed`, and for `stopped` empty after a user stop,
 * "replaced" when a redeploy ended it, or that nobody saw it end.
 */
export interface HistoryEntry {
  id: number
  project_id: string
  name: string
  status: 'stopped' | 'failed'
  reason: string
  /** The instance's spec as it was submitted. */
  yaml: string
  created_by?: string
  started_at: string
  ended_at: string
}

/**
 * The columns of a history list: name, final status, then the workload's
 * own columns, then started, ended and duration — the same order on every
 * History tab.
 */
export function historyColumns<T extends HistoryEntry>(
  nameHeader: string,
  specific: DataGridColumnDef<T>[],
): DataGridColumnDef<T>[] {
  return [
    {
      id: 'name',
      header: nameHeader,
      meta: { minWidth: 140 },
      cell: ({ row }) => <span className="block truncate font-medium">{row.original.name}</span>,
    },
    {
      id: 'status',
      header: 'Final Status',
      meta: { minWidth: 120 },
      cell: ({ row }) => <StatusBadge status={row.original.status} />,
    },
    ...specific,
    {
      id: 'started_at',
      header: 'Started',
      meta: { minWidth: 150 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.started_at)}</span>,
    },
    {
      id: 'ended_at',
      header: 'Ended',
      meta: { minWidth: 150 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.ended_at)}</span>,
    },
    {
      id: 'duration',
      header: 'Duration',
      meta: { minWidth: 90 },
      cell: ({ row }) => (
        <span className="text-xs text-muted-foreground">
          {fmtDuration(row.original.started_at, row.original.ended_at)}
        </span>
      ),
    },
  ]
}
