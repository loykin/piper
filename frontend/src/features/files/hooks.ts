import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { runKeys } from '@/features/runs/hooks'
import { uploadKeys } from '@/features/uploads/hooks'

export const fileKeys = {
  all: (projectId: string) => ['files', projectId] as const,
  page: (projectId: string, folder: string, limit: number, offset: number) =>
    ['files', projectId, folder, limit, offset] as const,
}

export function useFilesPaged(folder: string, limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: fileKeys.page(projectId, folder, limit, offset),
    queryFn: () => api.listFilesPaged(projectId, folder, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    // It reads the store; see useUploadsPaged for why such a query does not retry.
    retry: false,
  })
}

export function useDeleteFiles() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (paths: string[]) => api.deleteFiles(projectId, paths),
    // Also after a refusal: the other paths are gone.
    onSettled: () => Promise.all([
      fileKeys.all(projectId), runKeys.all(projectId), uploadKeys.uploadsAll(projectId),
    ].map(queryKey => qc.invalidateQueries({ queryKey }))),
  })
}
