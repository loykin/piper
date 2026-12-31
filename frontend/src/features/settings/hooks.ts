import { useQuery } from '@tanstack/react-query'
import { ApiError } from '@/lib/api'
import { backgroundPolling } from '@/lib/query'
import * as api from './api'

export const settingsKeys = {
  home: ['settings', 'home'] as const,
  member: (memberId: string) => ['settings', 'member', memberId] as const,
}

const live = {
  ...backgroundPolling(10000),
  // A 4xx (not a system admin, an older Member) cannot be fixed by retrying.
  retry: (failureCount: number, error: Error) => !(error instanceof ApiError && error.status >= 400 && error.status < 500) && failureCount < 1,
}

export function useHomeSettings() {
  return useQuery({ queryKey: settingsKeys.home, queryFn: api.getHomeSettings, ...live })
}

/** Member `memberId`'s settings and the live health of its parts; disabled until a Member is chosen. */
export function useMemberSettings(memberId: string) {
  return useQuery({ queryKey: settingsKeys.member(memberId), queryFn: () => api.getMemberSettings(memberId), enabled: !!memberId, ...live })
}
