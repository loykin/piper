// What an installation says about itself (GET /api/system/settings and
// /api/system/federation/members/{member_id}/settings). Sections and items are
// drawn as they come, so a newer Member can answer others.

export type SettingsHealthState = 'healthy' | 'degraded' | 'unreachable'

export interface SettingsHealth {
  state: SettingsHealthState
  /** Redacted by the server; empty when healthy. */
  message: string
}

export interface SettingsItem {
  /** The key of the config file; absent for a fact, such as a size. */
  key?: string
  label: string
  value: string
  /** Nobody set it. */
  default: boolean
  /** Worth seeing also as a default, such as when data is deleted. */
  always?: boolean
}

export interface SettingsSection {
  title: string
  health?: SettingsHealth
  items: SettingsItem[]
}

export interface SettingsSheet {
  sections: SettingsSection[]
}
