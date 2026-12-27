import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling } from '@/lib/query'

export const servingKeys = {
  all: (projectId: string) => ['serving', projectId] as const,
  list: (projectId: string) => ['serving', projectId, 'list'] as const,
  listPaged: (projectId: string, limit: number, offset: number) => ['serving', projectId, 'list', limit, offset] as const,
  one: (projectId: string, name: string) => ['serving', projectId, name] as const,
  historyPaged: (projectId: string, name: string, limit: number, offset: number) => ['serving', projectId, 'history', name, limit, offset] as const,
}

export function useServices() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.list(projectId),
    queryFn: () => api.listServing(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

/** Like `useServices`, but for a `limit`-paginated page — also returns `total`. */
export function useServicesPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.listPaged(projectId, limit, offset),
    queryFn: () => api.listServingPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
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

/** One page of ended deployments whose name contains `name` — also returns `total`. */
export function useServingHistoryPaged(name: string, limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: servingKeys.historyPaged(projectId, name, limit, offset),
    queryFn: () => api.listServingHistoryPaged(projectId, name, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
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
