import { fmtDate } from '@/lib/format'
import { runtimeLabel } from '@/features/system/runtime'
import { LOCAL_MEMBER_ID } from './api'
import type { FederationMember, MemberConnection } from './types'

/** A Member a system admin can pick, with whether it can be picked now. */
export interface MemberChoice {
  id: string
  connection: MemberConnection
  /** What its option label says beside the id: the runtime, when known, and the connection state ("Kubernetes, connected", "never connected"). */
  summary: string
  /** The connection state in full: "disconnected since …" for a disconnected Member. */
  detail: string
  /** Only a connected Member can be picked: every call to another answers 503. */
  disabled: boolean
}

export interface MemberChoices {
  /** Enabled Members of this Home, or only the Local Member when the Home has no federation directory. */
  members: MemberChoice[]
  /**
   * The Local Member when this Home runs one and it is connected, otherwise
   * the only connected Member; '' while loading, when none is connected and
   * when there is a choice to make.
   */
  defaultMemberId: string
  isLoading: boolean
  /** The federation directory could not be read; `members` is then the Local Member only. */
  directoryUnavailable: boolean
  /** Why no Member can be picked (no Member, or none connected); '' when one can. */
  blockedReason: string
}

/** The Local Member of a Home whose federation directory is unavailable: it runs in-process, so it is connected. */
const LOCAL_ONLY: Pick<FederationMember, 'id' | 'connection' | 'runtime' | 'disconnected_at'> = {
  id: LOCAL_MEMBER_ID, connection: 'connected', runtime: '', disconnected_at: null,
}

export const NO_MEMBER_CONNECTED = 'No Member is connected. Start a Member with the token from "piper member token".'
export const NO_MEMBERS = 'This Home has no Members. Configure home.members, or a runtime for the Local Member.'

const CONNECTION_LABEL: Record<MemberConnection, string> = {
  connected: 'connected',
  disconnected: 'disconnected',
  never_connected: 'never connected',
}

/** A Member's connection state in full, for badges and reasons: "connected", "disconnected since …", "never connected". */
export function memberConnectionStatus(member: Pick<FederationMember, 'connection' | 'disconnected_at'>): string {
  if (member.connection === 'disconnected' && member.disconnected_at) return `disconnected since ${fmtDate(member.disconnected_at)}`
  return CONNECTION_LABEL[member.connection]
}

/**
 * The choosable Members from the federation directory: its enabled
 * Members, each disabled unless connected. A Home without federation
 * routes (an embedded server) answers the directory with an error and has
 * only its Local Member. The default is the Local Member when the Home
 * runs one and it is connected, otherwise the only connected Member.
 */
export function resolveMemberChoices(
  directory: FederationMember[] | undefined,
  directoryUnavailable: boolean,
  isLoading: boolean,
): MemberChoices {
  const source = directoryUnavailable ? [LOCAL_ONLY] : (directory ?? []).filter(member => member.enabled)
  const members = source.map(member => ({
    id: member.id,
    connection: member.connection,
    summary: [runtimeLabel(member.runtime), CONNECTION_LABEL[member.connection]].filter(Boolean).join(', '),
    detail: memberConnectionStatus(member),
    disabled: member.connection !== 'connected',
  }))
  const connected = members.filter(member => !member.disabled)
  const defaultMemberId = connected.find(member => member.id === LOCAL_MEMBER_ID)?.id ?? (connected.length === 1 ? connected[0].id : '')
  let blockedReason = ''
  if (!isLoading && directory !== undefined && !directoryUnavailable) {
    if (members.length === 0) blockedReason = NO_MEMBERS
    else if (connected.length === 0) blockedReason = NO_MEMBER_CONNECTED
  }
  return { members, defaultMemberId, isLoading, directoryUnavailable, blockedReason }
}

/**
 * Why a page cannot act on memberId now: it is not connected (every call
 * to it answers 503) or not a Member of this Home. '' when it can, while
 * the directory loads, and when no Member is chosen.
 */
export function memberUnavailableReason(choices: MemberChoices, memberId: string): string {
  if (!memberId || choices.isLoading) return ''
  const member = choices.members.find(m => m.id === memberId)
  if (!member) return `${memberId} is not a Member of this Home.`
  return member.disabled ? `${memberId} is ${member.detail}; pick a connected Member.` : ''
}
