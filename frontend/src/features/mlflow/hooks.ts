import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { backgroundPolling } from '@/lib/query'
import { useProjectId } from '@/features/projects/context'
import * as api from './api'
import type { MLflowIntegrationRequest } from './types'
import type { ListQuery } from '@/lib/api'

export const mlflowKeys = {
  all: (projectId: string) => ['mlflow', projectId] as const,
  list: (projectId: string, query: ListQuery) => ['mlflow', projectId, 'list', query] as const,
  detail: (projectId: string, id: string) => ['mlflow', projectId, 'detail', id] as const,
  run: (projectId: string, runId: string) => ['mlflow', projectId, 'run', runId] as const,
}

export function useMLflowIntegrations(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: mlflowKeys.list(projectId, query),
    queryFn: () => api.listIntegrations(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
  })
}

// staleTime keeps a detail view opened right after its row was clicked in
// the list (see MLflowIntegrationsPage's onRowClick, which seeds this exact
// query key via setQueryData from the row's already-fetched data) from
// immediately re-fetching the same integration+backlog snapshot the list
// query just loaded.
export function useMLflowIntegration(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: mlflowKeys.detail(projectId, id),
    queryFn: () => api.getIntegration(projectId, id),
    enabled: !!projectId && !!id,
    staleTime: 10_000,
  })
}

export function useCreateMLflowIntegration() {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (value: MLflowIntegrationRequest) => api.createIntegration(projectId, value),
    onSuccess: () => client.invalidateQueries({ queryKey: mlflowKeys.all(projectId) }),
  })
}

export function useUpdateMLflowIntegration(id: string) {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (value: MLflowIntegrationRequest) => api.updateIntegration(projectId, id, value),
    onSuccess: () => client.invalidateQueries({ queryKey: mlflowKeys.all(projectId) }),
  })
}

export function useDeleteMLflowIntegration() {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.deleteIntegration(projectId, id),
    onSuccess: () => client.invalidateQueries({ queryKey: mlflowKeys.all(projectId) }),
  })
}

export function useTestMLflowIntegration() {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.testIntegration(projectId, id),
    onSettled: (_data, _error, id) => client.invalidateQueries({ queryKey: mlflowKeys.detail(projectId, id) }),
  })
}

export function useMLflowRunLinks(runId: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: mlflowKeys.run(projectId, runId),
    queryFn: () => api.listRunLinks(projectId, runId),
    enabled: !!projectId && !!runId,
    ...backgroundPolling(5000),
  })
}
