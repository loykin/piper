import type { DataGridColumnDef } from '@loykin/gridkit'
import { Badge } from '@/components/ui/badge'
import { fmtDate } from '@/lib/format'
import { AgentTokenStatus } from './components/AgentTokenStatus'
import type { AgentToken } from './types'

/** How a token is recognized without its secret: `piper_agent_1a2b3c4d…`. */
export function tokenPrefix(token: AgentToken): string {
  return `piper_agent_${token.display_prefix}…`
}

/** `showHolder`: the caller sees other users' tokens (a project admin). */
export function agentTokenColumns(showHolder: boolean): DataGridColumnDef<AgentToken>[] {
  return [
    {
      accessorKey: 'name',
      header: 'Name',
      meta: { minWidth: 160, flex: 1 },
      cell: ({ row }) => <span className="font-medium">{row.original.name}</span>,
    },
    {
      accessorKey: 'role',
      header: 'Role',
      meta: { minWidth: 100 },
      cell: ({ row }) => <Badge variant="outline">{row.original.role}</Badge>,
    },
    ...(showHolder ? [{
      accessorKey: 'username',
      header: 'Holder',
      meta: { minWidth: 140 },
      cell: ({ row }) => <span>{row.original.username || row.original.user_id}</span>,
    } satisfies DataGridColumnDef<AgentToken>] : []),
    {
      accessorKey: 'display_prefix',
      header: 'Prefix',
      meta: { width: 190, minWidth: 180 },
      cell: ({ row }) => <span className="font-mono text-xs text-muted-foreground">{tokenPrefix(row.original)}</span>,
    },
    {
      accessorKey: 'created_at',
      header: 'Created',
      meta: { minWidth: 150 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.created_at)}</span>,
    },
    {
      accessorKey: 'expires_at',
      header: 'Expires',
      meta: { minWidth: 150 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.expires_at)}</span>,
    },
    {
      accessorKey: 'last_used_at',
      header: 'Last Used',
      meta: { minWidth: 150 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.last_used_at ? fmtDate(row.original.last_used_at) : 'Never'}</span>,
    },
    {
      id: 'status',
      header: 'Status',
      meta: { minWidth: 100 },
      cell: ({ row }) => <AgentTokenStatus token={row.original} />,
    },
  ]
}
