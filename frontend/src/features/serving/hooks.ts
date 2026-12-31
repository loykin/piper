import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling } from '@/lib/query'
import type { ListQuery } from '@/lib/api'

export const servingKeys = {
  all: (projectId: string) => ['serving', projectId] as const,
  list: (projectId: string, query: ListQuery) => ['serving', projectId, 'list', query] as const,
  one: (projectId: string, name: string) => ['serving', projectId, name] as const,
  history: (projectId: string, query: ListQuery) => ['serving', projectId, 'history', query] as const,
}

export function useServices(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.list(projectId, query),
    queryFn: () => api.listServices(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
    ...backgroundPolling(5000),
  })
}

export function useService(name: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.one(projectId, name),
    queryFn: () => api.getServing(projectId, name),
    enabled: !!projectId && !!name,
    ...backgroundPolling(5000),
  })
}

/** Ended deployments. */
export function useServingHistory(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.history(projectId, query),
    queryFn: () => api.listServingHistory(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
  })
}

export function useCreateService() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ yaml, replace }: { yaml: string; replace: boolean }) => api.createServing(projectId, yaml, replace),
    onSuccess: () => qc.invalidateQueries({ queryKey: servingKeys.all(projectId) }),
  })
}

export function useDeleteService() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.deleteServing(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: servingKeys.all(projectId) }),
  })
}

export function useRestartService() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.restartServing(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: servingKeys.all(projectId) }),
  })
}
