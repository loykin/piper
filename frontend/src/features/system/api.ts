export type { SystemSettings } from './types'
import type { SystemSettings } from './types'
import { api } from '@/lib/api'
import { memberSystemPath } from '@/features/federation/api'

/** Member `memberId`'s settings (its runtime and artifact store), relayed by the Home. System admin only. */
export async function getSystemSettings(memberId: string): Promise<SystemSettings> {
  return api.get<SystemSettings>(memberSystemPath(memberId, '/settings'))
}
