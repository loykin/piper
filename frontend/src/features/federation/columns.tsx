import type { DataGridColumnDef } from '@loykin/gridkit'
import { Badge } from '@/components/ui/badge'
import { runtimeLabel } from '@/features/system/runtime'
import { fmtDate } from '@/lib/format'
import { MemberConnectionBadge } from './components/MemberConnectionBadge'
import type { FederationMember } from './types'

export const federationMemberColumns: DataGridColumnDef<FederationMember>[] = [
  {
    accessorKey: 'id',
    header: 'Member',
    meta: { minWidth: 200, flex: 1 },
    cell: ({ row }) => <span className="font-mono text-xs font-medium">{row.original.id}</span>,
  },
  {
    accessorKey: 'runtime',
    header: 'Runtime',
    meta: { width: 140, minWidth: 120 },
    cell: ({ row }) => <span className="text-xs">{runtimeLabel(row.original.runtime) || '—'}</span>,
  },
  {
    accessorKey: 'connection',
    header: 'Connection',
    meta: { width: 320, minWidth: 300 },
    cell: ({ row }) => <MemberConnectionBadge member={row.original} />,
  },
  {
    accessorKey: 'connected_at',
    header: 'Connected At',
    meta: { width: 200, minWidth: 180 },
    cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.connected_at)}</span>,
  },
  {
    accessorKey: 'enabled',
    header: 'Directory',
    meta: { minWidth: 140 },
    cell: ({ row }) => (
      <Badge variant={row.original.enabled ? 'outline' : 'secondary'}>
        {row.original.enabled ? 'Configured' : 'Removed'}
      </Badge>
    ),
  },
]
