import { useMemo } from 'react'
import { useMembers, useUsers } from '@/features/access/hooks'
import { useAuth, useIsSystemAdmin } from '@/features/auth/context'
import { buildActorNames } from './actors'

/** Names of the people behind executions, run requests and templates, by user id. */
export function useActorNames() {
  const { capabilities } = useAuth()
  const isSystemAdmin = useIsSystemAdmin()
  const members = useMembers()
  // The user directory exists only with authentication on; trusted mode is
  // system admin without it.
  const users = useUsers(isSystemAdmin && capabilities?.user_directory === true)
  return useMemo(() => buildActorNames(members.data, users.data), [members.data, users.data])
}
