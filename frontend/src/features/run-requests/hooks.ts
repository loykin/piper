import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { backgroundPolling, backgroundPollingNotifications } from '@/lib/query'
import { useProjectId } from '@/features/projects/context'
import { decideRunRequest, getRunRequest, listRunRequests, type RunRequestAction } from './api'

const keys = {
  all: (projectId: string) => ['run-requests', projectId] as const,
  list: (projectId: string, limit: number, offset: number) => ['run-requests', projectId, limit, offset] as const,
  one: (projectId: string, id: string) => ['run-requests', projectId, 'one', id] as const,
}

export function useRunRequests(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: keys.list(projectId, limit, offset),
    queryFn: () => listRunRequests(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: previous => previous,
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
