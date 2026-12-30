// notebooks feature hooks — React Query wrappers
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling, backgroundPollingNotifications } from '@/lib/query'

export const notebookKeys = {
  all: (projectId: string) => ['notebooks', projectId] as const,
  list: (projectId: string) => ['notebooks', projectId, 'list'] as const,
  listPaged: (projectId: string, limit: number, offset: number) =>
    ['notebooks', projectId, 'list', 'paged', limit, offset] as const,
  one: (projectId: string, name: string) => ['notebooks', projectId, name] as const,
  historyPaged: (projectId: string, name: string, limit: number, offset: number) =>
    ['notebooks', projectId, 'history', name, limit, offset] as const,
  volumes: (projectId: string) => ['notebook-volumes', projectId] as const,
  volumesPaged: (projectId: string, limit: number, offset: number) =>
    ['notebook-volumes', projectId, 'paged', limit, offset] as const,
  volumeFiles: (projectId: string, volumeId: string) =>
    ['notebook-volumes', projectId, volumeId, 'files'] as const,
}

export function useNotebooks() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.list(projectId),
    queryFn: () => api.listNotebooks(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

export function useNotebooksPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.listPaged(projectId, limit, offset),
    queryFn: () => api.listNotebooksPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    ...backgroundPolling(5000),
  })
}

export function useNotebook(name: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.one(projectId, name),
    queryFn: () => api.getNotebook(projectId, name),
    enabled: !!projectId && !!name,
    refetchInterval: (query) => {
      const status = query.state.data?.status
      return status === 'running' || status === 'provisioning' || status === 'starting'
        ? 3000 : 5000
    },
    ...backgroundPollingNotifications,
  })
}

/** One page of ended server runs whose name contains `name` — also returns `total`. */
export function useNotebookHistoryPaged(name: string, limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.historyPaged(projectId, name, limit, offset),
    queryFn: () => api.listNotebookHistoryPaged(projectId, name, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
  })
}

export function useCreateNotebook() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ yaml, volumeId }: { yaml: string; volumeId?: string }) =>
      api.createNotebook(projectId, yaml, volumeId),
    onSuccess: () => qc.invalidateQueries({ queryKey: notebookKeys.all(projectId) }),
  })
}

export function useStopNotebook() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.stopNotebook(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: notebookKeys.all(projectId) }),
  })
}

export function useStartNotebook() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.startNotebook(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: notebookKeys.all(projectId) }),
  })
}

export function useDeleteNotebook() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.deleteNotebook(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: notebookKeys.all(projectId) }),
  })
}

export function useNotebookVolumes() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.volumes(projectId),
    queryFn: () => api.listNotebookVolumes(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

/** Like `useNotebookVolumes`, but for a `limit`-paginated page — also returns `total`. */
export function useNotebookVolumesPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.volumesPaged(projectId, limit, offset),
    queryFn: () => api.listNotebookVolumesPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    ...backgroundPolling(5000),
  })
}

export function useVolumeFiles(volumeId: string, ext?: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.volumeFiles(projectId, volumeId),
    queryFn: () => api.listVolumeFiles(projectId, volumeId, ext),
    enabled: !!projectId && !!volumeId,
  })
}

/** Reads the notebook as it is now, so it is asked for, not cached. */
export function useNotebookCells(volumeId: string, tag: string) {
  const projectId = useProjectId()
  return useMutation({
    mutationFn: (path: string) => api.listNotebookCells(projectId, volumeId, path, tag),
  })
}

export function usePurgeVolume() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.purgeNotebookVolume(projectId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: notebookKeys.volumes(projectId) }),
  })
}
