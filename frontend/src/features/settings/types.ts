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
  label: string
  value: string
  /** What the value does and how to change it. */
  help?: string
}

export interface SettingsSection {
  title: string
  health?: SettingsHealth
  items: SettingsItem[]
}

export interface SettingsSheet {
  sections: SettingsSection[]
}
