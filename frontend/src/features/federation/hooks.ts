import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ApiError } from '@/lib/api'
import { backgroundPolling } from '@/lib/query'
import { listFederationMembers, listFederationMembersPaged } from './api'
import { resolveMemberChoices, type MemberChoices } from './members'

/** How often a Member's connection state is re-read: it changes as Members connect and disconnect. */
const CONNECTION_POLL_MS = 10_000

export const federationKeys = {
  members: () => ['federation', 'members'] as const,
  membersPaged: (limit: number, offset: number) => ['federation', 'members', 'paged', limit, offset] as const,
}

// A Home without federation routes answers 404, which a retry cannot
// change; only a transient failure is retried.
function retryTransient(failureCount: number, error: Error) {
  return !(error instanceof ApiError && error.status >= 400 && error.status < 500) && failureCount < 1
}

/** Every Member of this Home with its connection state, polled. */
export function useFederationMembers() {
  return useQuery({
    queryKey: federationKeys.members(),
    queryFn: listFederationMembers,
    retry: retryTransient,
    ...backgroundPolling(CONNECTION_POLL_MS),
  })
}

/** One page of the Members list, polled. */
export function useFederationMembersPaged(limit: number, offset: number) {
  return useQuery({
    queryKey: federationKeys.membersPaged(limit, offset),
    queryFn: () => listFederationMembersPaged(limit, offset),
    placeholderData: (prev) => prev,
    retry: retryTransient,
    ...backgroundPolling(CONNECTION_POLL_MS),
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
