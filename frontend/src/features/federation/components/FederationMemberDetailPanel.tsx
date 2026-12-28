import { PanelTemplate } from '@loykin/designkit'
import { runtimeLabel } from '@/features/system/runtime'
import { fmtDate } from '@/lib/format'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { useFederationMembers } from '../hooks'
import { LOCAL_MEMBER_ID } from '../api'
import { MemberConnectionBadge } from './MemberConnectionBadge'

// There is no single-Member endpoint; the directory holds only the
// configured Members, and `useFederationMembers` is the polled list the
// Member pickers share.
export function FederationMemberDetailPanel({ id }: { id: string }) {
  const query = useFederationMembers()
  const member = query.data?.find(m => m.id === id)
  if (!member) return <PanelPlaceholder query={query} noun="Member" />

  return (
    <PanelTemplate
      eyebrow={member.id === LOCAL_MEMBER_ID ? 'Local Member' : 'Remote Member'}
      title={member.id}
      status={<MemberConnectionBadge member={member} />}
      actions={<PanelCloseButton />}
    >
      <PanelTemplate.Section title="Connection">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Runtime">{runtimeLabel(member.runtime) || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Connected At">{fmtDate(member.connected_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Disconnected At">{fmtDate(member.disconnected_at)}</PanelTemplate.Row>
        </dl>
        <p className="mt-2 text-xs text-muted-foreground">
          {member.id === LOCAL_MEMBER_ID
            ? 'The Local Member runs in the Home process and is connected whenever the Home is up.'
            : 'Connection state is kept by this Home in memory: after a Home restart a Member shows never connected until it enrolls again.'}
        </p>
      </PanelTemplate.Section>
      <PanelTemplate.Section title="Directory">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Home">{member.home_id}</PanelTemplate.Row>
          <PanelTemplate.Row label="Configured At">{fmtDate(member.created_at)}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
