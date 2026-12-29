import type { DataGridColumnDef } from '@loykin/gridkit'
import StatusBadge from '@/shared/components/StatusBadge'
import type { TensorBoard } from './types'
import { fmtDate } from '@/lib/format'

export const tensorBoardColumns: DataGridColumnDef<TensorBoard>[] = [
  {
    accessorKey: 'name',
    header: 'Name',
    meta: { minWidth: 160 },
    cell: ({ row }) => <span className="block truncate font-medium">{row.original.name}</span>,
  },
  {
    accessorKey: 'status',
    header: 'Status',
    meta: { minWidth: 110 },
    cell: ({ row }) => <StatusBadge status={row.original.status} />,
  },
  {
    accessorKey: 'run_id',
    header: 'Run',
    meta: { minWidth: 140, flex: 1 },
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs text-muted-foreground" title={row.original.run_id}>{row.original.run_id}</span>
    ),
  },
  {
    accessorKey: 'artifact',
    header: 'Artifact',
    meta: { minWidth: 120 },
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs text-muted-foreground" title={row.original.artifact}>{row.original.artifact}</span>
    ),
  },
  {
    accessorKey: 'updated_at',
    header: 'Updated',
    meta: { minWidth: 150 },
    cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.updated_at)}</span>,
  },
]
