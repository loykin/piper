import { describe, expect, it } from 'vitest'
import type { ProjectMember, User } from '@/features/access/types'
import { actorDisplayName, buildActorNames } from './actors'

describe('execution actor names', () => {
  const members = [{ user_id: 'u-member', username: 'alice', role: 'member' }] as ProjectMember[]
  const users = [{ id: 'u-admin', username: 'root' }] as User[]

  it('resolves ids from the project members and, for admins, the user directory', () => {
    const names = buildActorNames(members, users)
    expect(actorDisplayName(names, 'u-member')).toBe('alice')
    expect(actorDisplayName(names, 'u-admin')).toBe('root')
  })

  it('falls back to the raw id, and shows a dash when there is no actor', () => {
    const names = buildActorNames(members)
    expect(actorDisplayName(names, 'u-admin')).toBe('u-admin')
    expect(actorDisplayName(names, undefined)).toBe('—')
  })
})
