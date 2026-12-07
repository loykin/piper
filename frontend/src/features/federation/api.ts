import { api, type Paged } from '@/lib/api'
import type { FederationMember } from './types'

/** internal/project/ref.go LocalMemberID: the Home's own Member, when it runs one. */
export const LOCAL_MEMBER_ID = 'member-local'

export async function listFederationMembers(): Promise<FederationMember[]> {
  return api.getList<FederationMember>('/api/system/federation/members')
}

export async function listFederationMembersPaged(limit: number, offset: number): Promise<Paged<FederationMember>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return api.getPaged<FederationMember>(`/api/system/federation/members?${params.toString()}`)
}

/**
 * The Home's path for one Member's system routes (settings, storage
 * settings, system credentials), which the Home relays to that Member.
 * `path` starts with '/'.
 */
export function memberSystemPath(memberId: string, path: string): string {
  return `/api/system/federation/members/${encodeURIComponent(memberId)}${path}`
}
