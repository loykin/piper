import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useProjectId } from '@/features/projects/context'
import * as api from './api'
import type { PutRetentionRequest } from './types'

export const retentionKeys = {
  all: (projectId: string) => ['retention', projectId] as const,
  one: (projectId: string) => ['retention', projectId, 'setting'] as const,
  preview: (projectId: string, periods: PutRetentionRequest) => ['retention', projectId, 'preview', periods] as const,
}

export function useRetention() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: retentionKeys.one(projectId),
    queryFn: () => api.getRetention(projectId),
    enabled: !!projectId,
  })
}

/** What the next pass would delete with `periods`, or nothing while they are not valid. */
export function useRetentionPreview(periods: PutRetentionRequest | undefined) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: retentionKeys.preview(projectId, periods ?? { files_days: null, run_days: null }),
    queryFn: () => api.previewRetention(projectId, periods!),
    enabled: !!projectId && !!periods,
  })
}

export function useSaveRetention() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (periods: PutRetentionRequest) => api.putRetention(projectId, periods),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: retentionKeys.all(projectId) })
      // A run tells when it is deleted.
      void qc.invalidateQueries({ queryKey: ['runs', projectId] })
    },
  })
}
