import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useProjectId } from '@/features/projects/context'
import * as api from './api'
import type { CreateAlertRuleRequest, PatchAlertRuleRequest } from './types'
import type { ListQuery } from '@/lib/api'

export const alertRuleKeys = {
  all: (projectId: string) => ['alert-rules', projectId] as const,
  list: (projectId: string, query: ListQuery) => ['alert-rules', projectId, 'list', query] as const,
  detail: (projectId: string, id: string) => ['alert-rules', projectId, 'detail', id] as const,
}

export function useAlertRules(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: alertRuleKeys.list(projectId, query),
    queryFn: () => api.listAlertRules(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
  })
}

export function useAlertRule(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: alertRuleKeys.detail(projectId, id),
    queryFn: () => api.getAlertRule(projectId, id),
    enabled: !!projectId && !!id,
  })
}

export function useCreateAlertRule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (request: CreateAlertRuleRequest) => api.createAlertRule(projectId, request),
    onSuccess: () => qc.invalidateQueries({ queryKey: alertRuleKeys.all(projectId) }),
  })
}

export function usePatchAlertRule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, request }: { id: string; request: PatchAlertRuleRequest }) => api.patchAlertRule(projectId, id, request),
    onSuccess: () => qc.invalidateQueries({ queryKey: alertRuleKeys.all(projectId) }),
  })
}

export function useDeleteAlertRule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.deleteAlertRule(projectId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: alertRuleKeys.all(projectId) }),
  })
}
