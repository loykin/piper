import type { DataGridColumnDef } from '@loykin/gridkit'
import { Link } from '@/lib/router'
import StatusBadge from '@/shared/components/StatusBadge'
import type { Schedule } from './api'
import type { Run } from '@/features/runs/types'
import { fmtDate } from '@/lib/format'

export const scheduleColumns: DataGridColumnDef<Schedule>[] = [
  {
    accessorKey: 'name',
    header: 'Name',
    meta: { flex: 1, minWidth: 160 },
    cell: ({ row: { original: schedule } }) => (
      <span className="flex min-w-0 items-baseline gap-1.5">
        <span className="truncate text-sm font-medium">{schedule.name}</span>
        {!!schedule.template_version && (
          <span className="shrink-0 text-xs text-muted-foreground" title={`${schedule.template_name} v${schedule.template_version}`}>v{schedule.template_version}</span>
        )}
      </span>
    ),
  },
  {
    id: 'schedule',
    header: 'Cron (UTC)',
    meta: { minWidth: 120 },
    cell: ({ row }) => (
      <span className="font-mono text-xs text-muted-foreground">
        {row.original.schedule_type === 'cron'
          ? row.original.cron_expr || '—'
          : row.original.schedule_type === 'once'
            ? fmtDate(row.original.next_run_at)
            : 'Immediate'}
      </span>
    ),
  },
  {
    id: 'next_run_at',
    header: 'Next Run',
    meta: { minWidth: 130 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">
        {row.original.enabled
          ? fmtDate(row.original.next_run_at)
          : row.original.schedule_type === 'once' ? 'Done' : '—'}
      </span>
    ),
  },
  {
    id: 'max_runs',
    header: 'Runs to Keep',
    meta: { minWidth: 110 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">
        {row.original.max_runs > 0 ? row.original.max_runs : 'All'}
      </span>
    ),
  },
  {
    id: 'last_run_at',
    header: 'Last Run',
    meta: { minWidth: 130 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">
        {row.original.last_run_at ? fmtDate(row.original.last_run_at) : '—'}
      </span>
    ),
  },
]

/** Runs created by one schedule, linking each to its run detail page; onOpen runs when a link is followed. */
export function makeScheduleRunColumns(projectId: string, onOpen?: () => void): DataGridColumnDef<Run>[] {
  return [
    {
      id: 'id',
      header: 'Run ID',
      meta: { minWidth: 160, flex: 1 },
      cell: ({ row }) => (
        <Link to={`/projects/${projectId}/runs/${row.original.id}`} onClick={onOpen} className="block truncate font-mono text-xs text-primary hover:underline">
          {row.original.id}
        </Link>
      ),
    },
    {
      id: 'status',
      header: 'Status',
      meta: { minWidth: 100 },
      cell: ({ row }) => <StatusBadge status={row.original.status} />,
    },
    {
      id: 'scheduled_at',
      header: 'Scheduled',
      meta: { minWidth: 140 },
      cell: ({ row }) => (
        <span className="text-xs text-muted-foreground">
          {fmtDate(row.original.scheduled_at)}
        </span>
      ),
    },
    {
      id: 'started_at',
      header: 'Started',
      meta: { minWidth: 140 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.started_at)}</span>,
    },
    {
      id: 'ended_at',
      header: 'Ended',
      meta: { minWidth: 140 },
      cell: ({ row }) => (
        <span className="text-xs text-muted-foreground">
          {row.original.ended_at ? fmtDate(row.original.ended_at) : '-'}
        </span>
      ),
    },
  ]
}
