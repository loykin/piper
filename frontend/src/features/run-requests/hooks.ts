import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { backgroundPolling, backgroundPollingNotifications } from '@/lib/query'
import { useProjectId } from '@/features/projects/context'
import { decideRunRequest, getRunRequest, listRunRequests, type RunRequestAction } from './api'
import type { ListQuery } from '@/lib/api'

const keys = {
  all: (projectId: string) => ['run-requests', projectId] as const,
  list: (projectId: string, query: ListQuery) => ['run-requests', projectId, 'list', query] as const,
  one: (projectId: string, id: string) => ['run-requests', projectId, 'one', id] as const,
}

export function useRunRequests(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: keys.list(projectId, query),
    queryFn: () => listRunRequests(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
    ...backgroundPolling(5000),
  })
}

export function useRunRequest(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: keys.one(projectId, id),
    queryFn: () => getRunRequest(projectId, id),
    enabled: !!projectId && !!id,
    refetchInterval: query => ['awaiting_approval', 'starting'].includes(query.state.data?.status ?? 'starting') ? 2000 : false,
    ...backgroundPollingNotifications,
  })
}

/** Approves, denies or cancels a request. A refusal means it changed, so it is read again either way. */
export function useDecideRunRequest(action: RunRequestAction) {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => decideRunRequest(projectId, id, action),
    onSettled: () => client.invalidateQueries({ queryKey: keys.all(projectId) }),
  })
}
