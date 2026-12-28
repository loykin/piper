import type { SystemSettings } from '@/features/system/types'

/**
 * A Member's connection state as the Home knows it (the tunnel server's, in
 * memory): after a Home restart every remote Member is never_connected
 * until it enrolls again; the Local Member is always connected.
 */
export type MemberConnection = 'connected' | 'disconnected' | 'never_connected'

export interface FederationMember {
  home_id: string
  id: string
  enabled: boolean
  connection: MemberConnection
  /** The runtime the Member named when it last connected; '' when never_connected. */
  runtime: SystemSettings['runtime']['type'] | ''
  /** When the current connection, or the last one when disconnected, was accepted. */
  connected_at: string | null
  /** When the last connection ended; set only when disconnected. */
  disconnected_at: string | null
  created_at: string
  updated_at: string
}
