import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ApiError } from '@/lib/api'
import { listFederationMembers } from './api'
import { resolveMemberChoices, type MemberChoices } from './members'

export const federationKeys = {
  members: () => ['federation', 'members'] as const,
}

export function useFederationMembers() {
  return useQuery({
    queryKey: federationKeys.members(),
    queryFn: listFederationMembers,
    staleTime: 10_000,
    // A Home without federation routes answers 404, which a retry cannot
    // change; only a transient failure is retried.
    retry: (failureCount, error) => !(error instanceof ApiError && error.status >= 400 && error.status < 500) && failureCount < 1,
  })
}

export type { MemberChoices } from './members'

/**
 * The Members a system admin can pick for a Member-scoped action (a
 * project's owner, a Member's storage settings and system credentials);
 * see resolveMemberChoices.
 */
export function useMemberChoices(): MemberChoices {
  const query = useFederationMembers()
  return useMemo(
    () => resolveMemberChoices(query.data, query.isError, query.isLoading),
    [query.data, query.isError, query.isLoading],
  )
}
