import { LOCAL_MEMBER_ID } from './api'
import type { FederationMember } from './types'

export interface MemberChoices {
  /** Enabled Members of this Home, or only the Local Member when the Home has no federation directory. */
  members: Pick<FederationMember, 'id' | 'status'>[]
  /** The Local Member when this Home runs one, otherwise the first Member; '' while loading or when there is none. */
  defaultMemberId: string
  isLoading: boolean
  /** The federation directory could not be read; `members` is then the Local Member only. */
  directoryUnavailable: boolean
}

/**
 * The choosable Members from the federation directory: its enabled
 * Members. A Home without federation routes (an embedded server) answers
 * the directory with an error and has only its Local Member. The default
 * is the Local Member when the Home runs one; a Home without one (no
 * runtime) defaults to its first remote Member.
 */
export function resolveMemberChoices(
  directory: FederationMember[] | undefined,
  directoryUnavailable: boolean,
  isLoading: boolean,
): MemberChoices {
  const members = directoryUnavailable
    ? [{ id: LOCAL_MEMBER_ID, status: 'offline' as const }]
    : (directory ?? []).filter(member => member.enabled)
  const defaultMemberId = members.some(member => member.id === LOCAL_MEMBER_ID) ? LOCAL_MEMBER_ID : members[0]?.id ?? ''
  return { members, defaultMemberId, isLoading, directoryUnavailable }
}
