export type { SettingsHealth, SettingsHealthState, SettingsItem, SettingsSection, SettingsSheet } from './types'

import type { SettingsSheet } from './types'
import { api } from '@/lib/api'
import { memberSystemPath } from '@/features/federation/api'

/** The Home's own settings. System admin only. */
export async function getHomeSettings(): Promise<SettingsSheet> {
  return api.get<SettingsSheet>('/api/system/settings')
}

/** Member `memberId`'s settings, relayed by the Home, which keeps no copy. System admin only. */
export async function getMemberSettings(memberId: string): Promise<SettingsSheet> {
  return api.get<SettingsSheet>(memberSystemPath(memberId, '/settings'))
}
