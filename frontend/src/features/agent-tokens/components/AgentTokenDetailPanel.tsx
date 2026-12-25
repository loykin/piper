import { Trash2 } from 'lucide-react'
import { PanelTemplate } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { useAuth } from '@/features/auth/context'
import { useCan, useProjectRole } from '@/features/projects/access'
import { fmtDate } from '@/lib/format'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { tokenPrefix } from '../columns'
import { AgentTokenStatus } from './AgentTokenStatus'
import { useAgentTokens } from '../hooks'
import type { AgentToken } from '../types'

// There is no single-token endpoint; the list is small and already loaded by
// the Connect tab.
export function AgentTokenDetailPanel({ id, onRevoke }: { id: string; onRevoke: (token: AgentToken) => void }) {
  const query = useAgentTokens()
  const can = useCan()
  const role = useProjectRole()
  const { user } = useAuth()
  const token = query.data?.find(t => t.id === id)
  if (!token) return <PanelPlaceholder query={query} noun="agent token" />
  // The server lets the holder or a project admin revoke a token.
  const canRevoke = can('DELETE /agent-tokens/{token_id}') && (role === 'admin' || token.user_id === user?.id)

  return (
    <PanelTemplate
      eyebrow="Agent Token"
      title={token.name}
      status={<AgentTokenStatus token={token} />}
      actions={
        <div className="flex items-center gap-1">
          {canRevoke && (
            <IconButton
              icon={<Trash2 />}
              label={`Revoke ${token.name}`}
              className="text-destructive hover:bg-destructive/10"
              onClick={() => onRevoke(token)}
            />
          )}
          <PanelCloseButton />
        </div>
      }
    >
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Prefix"><span className="font-mono text-xs">{tokenPrefix(token)}</span></PanelTemplate.Row>
          <PanelTemplate.Row label="Role">{token.role}</PanelTemplate.Row>
          <PanelTemplate.Row label="Holder">{token.username || token.user_id}</PanelTemplate.Row>
          <PanelTemplate.Row label="Created">{fmtDate(token.created_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Expires">{fmtDate(token.expires_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Last Used">{token.last_used_at ? fmtDate(token.last_used_at) : 'Never'}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
      <PanelTemplate.Section title="Access">
        <p className="text-xs text-muted-foreground">
          An agent using this token acts as {token.username || 'its holder'} on this project's MCP endpoint only,
          with at most the {token.role} role (lower if the holder's own role drops). The secret was shown once, at creation.
        </p>
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
