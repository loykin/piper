import { useQuery } from '@tanstack/react-query'
import { ApiError } from '@/lib/api'
import { backgroundPolling } from '@/lib/query'
import * as api from './api'

export const backendKeys = {
  member: (memberId: string) => ['backends', memberId] as const,
}

/** Member `memberId`'s backends and their live health; disabled until a Member is chosen. */
export function useMemberBackends(memberId: string) {
  return useQuery({
    queryKey: backendKeys.member(memberId),
    queryFn: () => api.getMemberBackends(memberId),
    enabled: !!memberId,
    ...backgroundPolling(10000),
    // A 4xx (not a system admin, unknown Member) cannot be fixed by retrying.
    retry: (failureCount, error) => !(error instanceof ApiError && error.status >= 400 && error.status < 500) && failureCount < 1,
  })
}
