import { api } from '@/lib/api'
import type { FederationMember } from './types'

/** internal/project/ref.go LocalMemberID: the Home's own Member, when it runs one. */
export const LOCAL_MEMBER_ID = 'member-local'

export async function listFederationMembers(): Promise<FederationMember[]> {
  return api.getList<FederationMember>('/api/system/federation/members')
}

/**
 * The Home's path for one Member's system routes (settings, storage
 * settings, system credentials), which the Home relays to that Member.
 * `path` starts with '/'.
 */
export function memberSystemPath(memberId: string, path: string): string {
  return `/api/system/federation/members/${encodeURIComponent(memberId)}${path}`
}
