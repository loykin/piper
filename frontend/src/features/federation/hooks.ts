import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ApiError, MAX_ROWS, type ListQuery } from '@/lib/api'
import { backgroundPolling } from '@/lib/query'
import { listFederationMembers } from './api'
import { resolveMemberChoices, type MemberChoices } from './members'

/** How often a Member's connection state is re-read: it changes as Members connect and disconnect. */
const CONNECTION_POLL_MS = 10_000

export const federationKeys = {
  members: (query: ListQuery) => ['federation', 'members', query] as const,
}

// A Home without federation routes answers 404, which a retry cannot
// change; only a transient failure is retried.
function retryTransient(failureCount: number, error: Error) {
  return !(error instanceof ApiError && error.status >= 400 && error.status < 500) && failureCount < 1
}

/** The Members of this Home with their connection state, polled. */
export function useFederationMembers(query: ListQuery) {
  return useQuery({
    queryKey: federationKeys.members(query),
    queryFn: () => listFederationMembers(query),
    placeholderData: (prev) => prev,
    retry: retryTransient,
    ...backgroundPolling(CONNECTION_POLL_MS),
  })
}

export type { MemberChoices } from './members'

/**
 * The Members a system admin can pick for a Member-scoped action (a
 * project's owner, a Member's settings and system credentials);
 * see resolveMemberChoices.
 */
export function useMemberChoices(): MemberChoices {
  const query = useFederationMembers({ limit: MAX_ROWS })
  return useMemo(
    () => resolveMemberChoices(query.data?.items, query.isError, query.isLoading),
    [query.data?.items, query.isError, query.isLoading],
  )
}
