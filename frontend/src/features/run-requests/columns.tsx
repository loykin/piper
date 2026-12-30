import type { DataGridColumnDef } from '@loykin/gridkit'
import { fmtDate } from '@/lib/format'
import StatusBadge from '@/shared/components/StatusBadge'
import { actorDisplayName } from '@/features/notebook-executions/actors'
import type { AgentRunRequest } from './types'

export function getRunRequestColumns(actorNames: ReadonlyMap<string, string>): DataGridColumnDef<AgentRunRequest>[] {
  return [
    { accessorKey: 'template_name', header: 'Pipeline', cell: ({ row }) => `${row.original.template_name} v${row.original.template_version}` },
    { accessorKey: 'experiment', header: 'Experiment', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.experiment || '—'}</span> },
    { id: 'runs', header: 'Runs', cell: ({ row }) => row.original.runs.length },
    { accessorKey: 'status', header: 'Status', cell: ({ row }) => <StatusBadge status={row.original.status} /> },
    { accessorKey: 'requested_by', header: 'Requested by', cell: ({ row }) => <span className="text-xs text-muted-foreground">{actorDisplayName(actorNames, row.original.requested_by)}</span> },
    { accessorKey: 'created_at', header: 'Requested', cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.created_at)}</span> },
  ]
}
