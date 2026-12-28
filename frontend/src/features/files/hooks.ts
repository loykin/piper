import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { runKeys } from '@/features/runs/hooks'
import { uploadKeys } from '@/features/uploads/hooks'

export const fileKeys = {
  all: (projectId: string) => ['files', projectId] as const,
  page: (projectId: string, prefix: string, limit: number, offset: number) =>
    ['files', projectId, prefix, limit, offset] as const,
}

export function useFilesPaged(prefix: string, limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: fileKeys.page(projectId, prefix, limit, offset),
    queryFn: () => api.listFilesPaged(projectId, prefix, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    // It reads the store; see useUploadsPaged for why such a query does not retry.
    retry: false,
  })
}

/** Runs and models are read from the same store. */
function useInvalidateStore() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return () => Promise.all([
    fileKeys.all(projectId), runKeys.all(projectId), uploadKeys.uploadsAll(projectId),
  ].map(queryKey => qc.invalidateQueries({ queryKey })))
}

export function useUploadFiles() {
  const projectId = useProjectId()
  const invalidate = useInvalidateStore()
  return useMutation({
    mutationFn: ({ folder, files }: { folder: string; files: File[] }) => api.uploadFiles(projectId, folder, files),
    // Also after a failure: the files before it are stored.
    onSettled: invalidate,
  })
}

export function useDeleteFiles() {
  const projectId = useProjectId()
  const invalidate = useInvalidateStore()
  return useMutation({
    mutationFn: (paths: string[]) => api.deleteFiles(projectId, paths),
    // Also after a refusal: the other paths are gone.
    onSettled: invalidate,
  })
}
