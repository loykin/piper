import StatusBadge from '@/shared/components/StatusBadge'
import { memberConnectionStatus } from '../members'
import type { FederationMember } from '../types'

/** A Member's connection state: connected, disconnected since …, never connected. */
export function MemberConnectionBadge({ member }: { member: Pick<FederationMember, 'connection' | 'disconnected_at'> }) {
  return <StatusBadge status={member.connection} label={memberConnectionStatus(member)} />
}
