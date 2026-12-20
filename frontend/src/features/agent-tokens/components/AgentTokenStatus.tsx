import StatusBadge from '@/shared/components/StatusBadge'
import type { AgentToken } from '../types'

/** Active, or Expired once `expires_at` has passed (the server computes `expired`). */
export function AgentTokenStatus({ token }: { token: AgentToken }) {
  return token.expired ? <StatusBadge status="disabled" label="Expired" /> : <StatusBadge status="enabled" label="Active" />
}
