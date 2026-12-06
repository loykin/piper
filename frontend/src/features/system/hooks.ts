import { useQuery } from '@tanstack/react-query'
import { useProjectContext } from '@/features/projects/context'
import * as api from './api'

export const systemKeys = {
  settings: (memberId: string) => ['system', memberId, 'settings'] as const,
}

/** Member `memberId`'s settings; disabled until a Member is chosen. */
export function useSystemSettings(memberId: string) {
  return useQuery({
    queryKey: systemKeys.settings(memberId),
    queryFn: () => api.getSystemSettings(memberId),
    enabled: !!memberId,
  })
}

/**
 * The settings of the Member that owns the current project: its runtime is
 * the one the project's runs, notebooks and services execute on.
 */
export function useProjectSystemSettings() {
  const { projectId, projects } = useProjectContext()
  const ownerMemberId = projects.find(project => project.id === projectId)?.owner_member_id ?? ''
  return useSystemSettings(ownerMemberId)
}
