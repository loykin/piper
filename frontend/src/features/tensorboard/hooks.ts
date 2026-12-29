import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling } from '@/lib/query'

const tensorBoardKeys = {
  all: (projectId: string) => ['tensorboards', projectId] as const,
  listPaged: (projectId: string, limit: number, offset: number) => ['tensorboards', projectId, 'list', limit, offset] as const,
  one: (projectId: string, name: string) => ['tensorboards', projectId, 'one', name] as const,
}

export function useTensorBoardsPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: tensorBoardKeys.listPaged(projectId, limit, offset),
    queryFn: () => api.listTensorBoardsPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    ...backgroundPolling(5000),
  })
}

export function useTensorBoard(name: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: tensorBoardKeys.one(projectId, name),
    queryFn: () => api.getTensorBoard(projectId, name),
    enabled: !!projectId && !!name,
    ...backgroundPolling(5000),
  })
}

export function useStartTensorBoard() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (yaml: string) => api.startTensorBoard(projectId, yaml),
    // Also after a failure: one the runtime could not start is listed with its reason.
    onSettled: () => qc.invalidateQueries({ queryKey: tensorBoardKeys.all(projectId) }),
  })
}

export function useDeleteTensorBoard() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.deleteTensorBoard(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: tensorBoardKeys.all(projectId) }),
  })
}

export function useRestartTensorBoard() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.restartTensorBoard(projectId, name),
    onSettled: () => qc.invalidateQueries({ queryKey: tensorBoardKeys.all(projectId) }),
  })
}
