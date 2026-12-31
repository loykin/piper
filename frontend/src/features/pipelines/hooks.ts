import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { addExamplePipeline } from './example'
import type { CreatePipelineRequest, TriggerRunRequest } from './types'
import { useProjectId } from '@/features/projects/context'

export const pipelineKeys = {
  all: (projectId: string) => ['pipelines', projectId] as const,
  list: (projectId: string, query: api.PipelineQuery) => ['pipelines', projectId, 'list', query] as const,
  one: (projectId: string, id: string) => ['pipelines', projectId, id] as const,
}

export function usePipelines(query: api.PipelineQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: pipelineKeys.list(projectId, query),
    queryFn: () => api.listPipelines(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
    staleTime: 30_000,
  })
}

export function useCreatePipeline() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreatePipelineRequest) => api.createPipeline(projectId, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: pipelineKeys.all(projectId) }),
  })
}

/** Adds the example pipeline (example.ts) to the current project. */
export function useAddExamplePipeline() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => addExamplePipeline(projectId),
    onSuccess: () => qc.invalidateQueries({ queryKey: pipelineKeys.all(projectId) }),
  })
}

export function usePipeline(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: pipelineKeys.one(projectId, id),
    queryFn: () => api.getPipeline(projectId, id),
    enabled: !!projectId && !!id,
  })
}

export function useDeletePipeline() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.deletePipeline(projectId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: pipelineKeys.all(projectId) }),
  })
}

export function useRunPipeline() {
  const projectId = useProjectId()
  return useMutation({
    mutationFn: ({ id, req }: { id: string; req?: TriggerRunRequest }) =>
      api.runPipeline(projectId, id, req),
  })
}

