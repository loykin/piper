import type { QueryClient } from '@tanstack/react-query'
import { ApiError } from '@/lib/api'
import { authKeys } from '@/features/auth/context'
import { projectKeys } from './hooks'

/**
 * The one rule for a stale view of access. What the UI shows a caller may do
 * comes from two cached sources: the project list (each project's `role`)
 * and the identity (its system-admin flag). A 403 means the server no longer grants
 * what the UI offered, so both are refetched; a 401 means the session is gone
 * (signed out in another tab), so the identity is; a 404 under /api/projects/ may
 * mean the project itself is gone, so the list is refetched. ProjectLayout,
 * the system gate and useCan() then follow the new answer. Installed once, on
 * the QueryClient's query and mutation caches (main.tsx); no polling.
 */
export function refetchAccessOnDenied(queryClient: QueryClient, error: unknown) {
  if (!(error instanceof ApiError)) return
  if (error.status === 403) {
    void queryClient.invalidateQueries({ queryKey: projectKeys.list() })
    void queryClient.invalidateQueries({ queryKey: authKeys.me() })
  } else if (error.status === 401) {
    void queryClient.invalidateQueries({ queryKey: authKeys.me() })
  } else if (error.status === 404 && error.url.startsWith('/api/projects/')) {
    void queryClient.invalidateQueries({ queryKey: projectKeys.list() })
  }
}
