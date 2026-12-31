// notebooks feature hooks — React Query wrappers
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling, backgroundPollingNotifications } from '@/lib/query'
import type { ListQuery } from '@/lib/api'

export const notebookKeys = {
  all: (projectId: string) => ['notebooks', projectId] as const,
  list: (projectId: string, query: api.NotebookQuery) => ['notebooks', projectId, 'list', query] as const,
  one: (projectId: string, name: string) => ['notebooks', projectId, name] as const,
  history: (projectId: string, query: ListQuery) => ['notebooks', projectId, 'history', query] as const,
  volumes: (projectId: string) => ['notebook-volumes', projectId] as const,
  volumeList: (projectId: string, query: api.VolumeQuery) => ['notebook-volumes', projectId, 'list', query] as const,
  volume: (projectId: string, id: string) => ['notebook-volumes', projectId, 'one', id] as const,
  volumeFiles: (projectId: string, volumeId: string) =>
    ['notebook-volumes', projectId, volumeId, 'files'] as const,
}

export function useNotebooks(query: api.NotebookQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.list(projectId, query),
    queryFn: () => api.listNotebooks(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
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

/** Ended server runs. */
export function useNotebookHistory(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.history(projectId, query),
    queryFn: () => api.listNotebookHistory(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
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

export function useNotebookVolumes(query: api.VolumeQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.volumeList(projectId, query),
    queryFn: () => api.listNotebookVolumes(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
    ...backgroundPolling(5000),
  })
}

export function useNotebookVolume(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: notebookKeys.volume(projectId, id),
    queryFn: () => api.getNotebookVolume(projectId, id),
    enabled: !!projectId && !!id,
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
