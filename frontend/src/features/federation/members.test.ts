import { describe, expect, it } from 'vitest'
import { memberSystemPath } from './api'
import { resolveMemberChoices } from './members'
import type { FederationMember } from './types'

function member(id: string, enabled = true): FederationMember {
  return {
    home_id: 'home-1', id, enabled, status: 'online',
    last_connected_at: null, last_disconnected_at: null,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

describe('resolveMemberChoices', () => {
  it('defaults to the Local Member when the Home runs one', () => {
    const choices = resolveMemberChoices([member('member-a'), member('member-local')], false, false)
    expect(choices.defaultMemberId).toBe('member-local')
    expect(choices.members.map(m => m.id)).toEqual(['member-a', 'member-local'])
  })

  it('defaults to the first remote Member on a Home without a Local Member', () => {
    const choices = resolveMemberChoices([member('member-a'), member('member-b')], false, false)
    expect(choices.defaultMemberId).toBe('member-a')
  })

  it('leaves out disabled Members', () => {
    const choices = resolveMemberChoices([member('member-old', false), member('member-b')], false, false)
    expect(choices.members.map(m => m.id)).toEqual(['member-b'])
    expect(choices.defaultMemberId).toBe('member-b')
  })

  it('offers only the Local Member when the directory is unavailable', () => {
    const choices = resolveMemberChoices(undefined, true, false)
    expect(choices.members.map(m => m.id)).toEqual(['member-local'])
    expect(choices.defaultMemberId).toBe('member-local')
    expect(choices.directoryUnavailable).toBe(true)
  })

  it('has no default while the directory loads', () => {
    expect(resolveMemberChoices(undefined, false, true).defaultMemberId).toBe('')
  })
})

describe('memberSystemPath', () => {
  it('builds the Home path of a Member system route', () => {
    expect(memberSystemPath('member-local', '/settings')).toBe('/api/system/federation/members/member-local/settings')
    expect(memberSystemPath('a/b', '/credentials')).toBe('/api/system/federation/members/a%2Fb/credentials')
  })
})
