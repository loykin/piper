import { api, type ListQuery, type Paged } from '@/lib/api'
import type { FederationMember } from './types'

/** internal/project/ref.go LocalMemberID: the Home's own Member, when it runs one. */
export const LOCAL_MEMBER_ID = 'member-local'

export async function listFederationMembers(query: ListQuery): Promise<Paged<FederationMember>> {
  return api.getPaged<FederationMember>('/api/system/federation/members', query)
}

/**
 * The Home's path for one Member's system routes (backends,
 * system credentials), which the Home relays to that Member.
 * `path` starts with '/'.
 */
export function memberSystemPath(memberId: string, path: string): string {
  return `/api/system/federation/members/${encodeURIComponent(memberId)}${path}`
}
