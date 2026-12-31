import { useMemo } from 'react'
import { useMembers, useUsers } from '@/features/access/hooks'
import { useAuth, useIsSystemAdmin } from '@/features/auth/context'
import { MAX_ROWS } from '@/lib/api'
import { buildActorNames } from './actors'

/** Names of the people with these user ids: who asked for or decided something. */
export function useActorNames(ids: readonly (string | undefined)[] = []) {
  const { capabilities } = useAuth()
  const isSystemAdmin = useIsSystemAdmin()
  const wanted = [...new Set(ids)].filter((id): id is string => !!id).sort()
  const members = useMembers({ user_id: wanted, limit: MAX_ROWS }, wanted.length > 0)
  // The user directory exists only with authentication on; trusted mode is
  // system admin without it.
  const users = useUsers({ id: wanted, limit: MAX_ROWS }, wanted.length > 0 && isSystemAdmin && capabilities?.user_directory === true)
  return useMemo(() => buildActorNames(members.data?.items, users.data?.items), [members.data, users.data])
}
