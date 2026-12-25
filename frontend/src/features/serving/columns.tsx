import type { DataGridColumnDef } from '@loykin/gridkit'
import StatusBadge from '@/shared/components/StatusBadge'
import type { Service, ServiceHistory } from './api'
import { fmtDate } from '@/lib/format'
import { historyColumns } from '@/shared/history'

export const serviceColumns: DataGridColumnDef<Service>[] = [
  {
    accessorKey: 'name',
    header: 'Name',
    meta: { minWidth: 160 },
    cell: ({ row }) => (
      <span className="block truncate font-medium">{row.original.name}</span>
    ),
  },
  {
    accessorKey: 'status',
    header: 'Status',
    meta: { minWidth: 110 },
    cell: ({ row }) => <StatusBadge status={row.original.status} />,
  },
  {
    accessorKey: 'artifact',
    header: 'Artifact',
    meta: { minWidth: 160, flex: 1 },
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs text-muted-foreground" title={row.original.artifact || undefined}>
        {row.original.artifact || '—'}
      </span>
    ),
  },
  {
    id: 'namespace',
    header: 'Namespace',
    meta: { minWidth: 100 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">{row.original.namespace || 'local'}</span>
    ),
  },
  {
    accessorKey: 'endpoint',
    header: 'Endpoint',
    meta: { minWidth: 160 },
    cell: ({ row }) => {
      const ep = row.original.status === 'running' && row.original.endpoint
      return ep ? (
        <a href={ep} target="_blank" rel="noreferrer"
          className="block truncate font-mono text-xs text-primary hover:underline"
          title={ep}
          onClick={e => e.stopPropagation()}>
          {ep}
        </a>
      ) : <span className="text-xs text-muted-foreground">—</span>
    },
  },
  {
    accessorKey: 'updated_at',
    header: 'Updated',
    meta: { minWidth: 150 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">
        {fmtDate(row.original.updated_at)}
      </span>
    ),
  },
]

export const serviceHistoryColumns = historyColumns<ServiceHistory>('Service', [
  {
    id: 'artifact',
    header: 'Artifact',
    meta: { minWidth: 140, flex: 1 },
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs text-muted-foreground" title={row.original.artifact || undefined}>
        {row.original.artifact || '—'}
      </span>
    ),
  },
  {
    id: 'run_id',
    header: 'Source Run',
    meta: { minWidth: 160 },
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs text-muted-foreground" title={row.original.run_id || undefined}>
        {row.original.run_id || '—'}
      </span>
    ),
  },
  {
    id: 'namespace',
    header: 'Namespace',
    meta: { minWidth: 100 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">{row.original.namespace || 'local'}</span>
    ),
  },
])
