import { describe, expect, it } from 'vitest'
import { fmtDate } from '@/lib/format'
import { memberSystemPath } from './api'
import { NO_MEMBER_CONNECTED, NO_MEMBERS, memberConnectionStatus, memberUnavailableReason, resolveMemberChoices } from './members'
import type { FederationMember, MemberConnection } from './types'

const DISCONNECTED_AT = '2026-12-01T11:00:00Z'

function member(id: string, connection: MemberConnection = 'connected', enabled = true): FederationMember {
  return {
    home_id: 'home-1', id, enabled, connection, runtime: connection === 'never_connected' ? '' : 'k8s',
    connected_at: connection === 'never_connected' ? null : '2026-12-01T10:00:00Z',
    disconnected_at: connection === 'disconnected' ? DISCONNECTED_AT : null,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

describe('resolveMemberChoices', () => {
  it('defaults to the Local Member when the Home runs one', () => {
    const choices = resolveMemberChoices([member('member-a'), member('member-local')], false, false)
    expect(choices.defaultMemberId).toBe('member-local')
    expect(choices.members.map(m => m.id)).toEqual(['member-a', 'member-local'])
    expect(choices.blockedReason).toBe('')
  })

  it('defaults to the only connected Member on a Home without a Local Member', () => {
    const choices = resolveMemberChoices([member('member-a', 'never_connected'), member('member-b')], false, false)
    expect(choices.defaultMemberId).toBe('member-b')
  })

  it('leaves the choice open between several connected Members', () => {
    const choices = resolveMemberChoices([member('member-b'), member('member-c')], false, false)
    expect(choices.defaultMemberId).toBe('')
    expect(choices.blockedReason).toBe('')
  })

  it('lists Members that are not connected but disables them, with their runtime and state', () => {
    const choices = resolveMemberChoices([member('member-a', 'disconnected'), member('member-b', 'never_connected'), member('member-c')], false, false)
    expect(choices.members.map(m => [m.id, m.disabled, m.summary, m.detail])).toEqual([
      ['member-a', true, 'Kubernetes, disconnected', `disconnected since ${fmtDate(DISCONNECTED_AT)}`],
      ['member-b', true, 'never connected', 'never connected'],
      ['member-c', false, 'Kubernetes, connected', 'connected'],
    ])
  })

  it('leaves out disabled directory entries', () => {
    const choices = resolveMemberChoices([member('member-old', 'connected', false), member('member-b')], false, false)
    expect(choices.members.map(m => m.id)).toEqual(['member-b'])
    expect(choices.defaultMemberId).toBe('member-b')
  })

  it('has no default and is blocked when no Member is connected', () => {
    const choices = resolveMemberChoices([member('member-a', 'disconnected'), member('member-b', 'never_connected')], false, false)
    expect(choices.defaultMemberId).toBe('')
    expect(choices.blockedReason).toBe(NO_MEMBER_CONNECTED)
  })

  it('is blocked when the Home has no Members', () => {
    expect(resolveMemberChoices([], false, false).blockedReason).toBe(NO_MEMBERS)
  })

  it('offers only the connected Local Member when the directory is unavailable', () => {
    const choices = resolveMemberChoices(undefined, true, false)
    expect(choices.members).toEqual([{ id: 'member-local', connection: 'connected', summary: 'connected', detail: 'connected', disabled: false }])
    expect(choices.defaultMemberId).toBe('member-local')
    expect(choices.directoryUnavailable).toBe(true)
    expect(choices.blockedReason).toBe('')
  })

  it('has no default and no block while the directory loads', () => {
    const choices = resolveMemberChoices(undefined, false, true)
    expect(choices.defaultMemberId).toBe('')
    expect(choices.blockedReason).toBe('')
  })
})

describe('memberUnavailableReason', () => {
  const choices = resolveMemberChoices([member('member-local'), member('member-a', 'never_connected'), member('member-b', 'disconnected')], false, false)

  it('is empty for a connected Member and for no choice', () => {
    expect(memberUnavailableReason(choices, 'member-local')).toBe('')
    expect(memberUnavailableReason(choices, '')).toBe('')
  })

  it('names a Member that is not connected or not of this Home', () => {
    expect(memberUnavailableReason(choices, 'member-a')).toBe('member-a is never connected; pick a connected Member.')
    expect(memberUnavailableReason(choices, 'member-b')).toBe(`member-b is disconnected since ${fmtDate(DISCONNECTED_AT)}; pick a connected Member.`)
    expect(memberUnavailableReason(choices, 'member-x')).toBe('member-x is not a Member of this Home.')
  })

  it('waits for the directory', () => {
    expect(memberUnavailableReason(resolveMemberChoices(undefined, false, true), 'member-a')).toBe('')
  })
})

describe('memberConnectionStatus', () => {
  it('says each state in words', () => {
    expect(memberConnectionStatus({ connection: 'connected', disconnected_at: null })).toBe('connected')
    expect(memberConnectionStatus({ connection: 'disconnected', disconnected_at: DISCONNECTED_AT })).toBe(`disconnected since ${fmtDate(DISCONNECTED_AT)}`)
    expect(memberConnectionStatus({ connection: 'never_connected', disconnected_at: null })).toBe('never connected')
  })
})

describe('memberSystemPath', () => {
  it('builds the Home path of a Member system route', () => {
    expect(memberSystemPath('member-local', '/settings')).toBe('/api/system/federation/members/member-local/settings')
    expect(memberSystemPath('a/b', '/credentials')).toBe('/api/system/federation/members/a%2Fb/credentials')
  })
})
