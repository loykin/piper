import type { DataGridColumnDef } from '@loykin/gridkit'
import { fmtDate } from '@/lib/format'
import StatusBadge from '@/shared/components/StatusBadge'
import type { NotebookExecution } from './types'
import { actorDisplayName } from './actors'

/** Columns for the project's notebook execution list; `actorNames` resolves requester ids to usernames. */
export function getExecutionColumns(actorNames: ReadonlyMap<string, string>): DataGridColumnDef<NotebookExecution>[] {
  return [
    { accessorKey: 'notebook_name', header: 'Notebook' },
    { accessorKey: 'notebook_path', header: 'Path' },
    { accessorKey: 'status', header: 'Status', cell: ({ row }) => <StatusBadge status={row.original.status} /> },
    { id: 'progress', header: 'Progress', cell: ({ row }) => `${row.original.current_cell} / ${row.original.total_cells}` },
    { accessorKey: 'requested_by', header: 'Requested by', cell: ({ row }) => actorDisplayName(actorNames, row.original.requested_by) },
    { accessorKey: 'queued_at', header: 'Queued', cell: ({ row }) => fmtDate(row.original.queued_at) },
  ]
}
