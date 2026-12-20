export type {
  ArtifactStoreBackend, ArtifactStoreStatus, BackendHealth, BackendState, MemberBackends, StatsStatus,
} from './types'

import type { MemberBackends } from './types'
import { api } from '@/lib/api'
import { memberSystemPath } from '@/features/federation/api'

/**
 * Member `memberId`'s artifact store and statistics backends and their
 * health, relayed by the Home. Read-only: the backends are the Member's
 * storage: and stats: config blocks, applied on restart. System admin only.
 */
export async function getMemberBackends(memberId: string): Promise<MemberBackends> {
  return api.get<MemberBackends>(memberSystemPath(memberId, '/backends'))
}
