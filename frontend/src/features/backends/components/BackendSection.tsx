import type { ReactNode } from 'react'
import { DataBodyTemplate } from '@loykin/designkit'
import { Badge } from '@/components/ui/badge'
import StatusBadge from '@/shared/components/StatusBadge'
import type { BackendHealth } from '../types'

// The Member a section belongs to: the one chosen in the page's Member
// selector, whose backends and system credentials the Home relays.
export function MemberScopedBadge({ memberId }: { memberId: string }) {
  if (!memberId) return null
  return (
    <Badge
      variant="outline"
      className="ml-2 align-middle text-xs font-normal"
      title="Belongs only to this Member, not to any other Member of this Home."
    >
      {memberId}
    </Badge>
  )
}

interface BackendSectionProps {
  title: string
  /** The Member whose backend this shows. */
  memberId: string
  /** Live health; omitted for a section that has none of its own. */
  health?: BackendHealth
  description?: string
  children?: ReactNode
}

// One backend of a Member: its title, health and read-only fields. The
// health message is redacted by the server.
export function BackendSection({ title, memberId, health, description, children }: BackendSectionProps) {
  return (
    <DataBodyTemplate.Group
      layout="stacked"
      title={<>{title}<MemberScopedBadge memberId={memberId} /></>}
      description={description}
      actions={health && <StatusBadge status={health.state} />}
    >
      {health?.message && (
        <DataBodyTemplate.Field label="Last Error">
          <span className="break-all text-sm">{health.message}</span>
        </DataBodyTemplate.Field>
      )}
      {children}
    </DataBodyTemplate.Group>
  )
}
