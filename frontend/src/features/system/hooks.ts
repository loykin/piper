import { useQuery } from '@tanstack/react-query'
import { useProjectId } from '@/features/projects/context'
import * as api from './api'

export const systemKeys = {
  settings: (projectId: string) => ['system', projectId, 'settings'] as const,
}

/**
 * The settings of the Member that owns the current project: its runtime is
 * the one the project's runs, notebooks and services execute on, and its
 * integrations switches decide what the project's integrations do.
 */
export function useProjectSystemSettings() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: systemKeys.settings(projectId),
    queryFn: () => api.getProjectSystemSettings(projectId),
    enabled: !!projectId,
  })
}
