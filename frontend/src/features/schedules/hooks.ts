// schedules feature hooks — React Query wrappers
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import type { CreateScheduleOptions, DeployTemplateRequest, Schedule } from './types'
import { useProjectId } from '@/features/projects/context'
import { usePipeline } from '@/features/pipelines/hooks'
import { schedulePipelineYaml } from './source'
import { backgroundPolling } from '@/lib/query'
import { runKeys } from '@/features/runs/hooks'
import { useDebouncedValue } from '@/shared/hooks/useDebouncedValue'

export const scheduleKeys = {
  all: (projectId: string) => ['schedules', projectId] as const,
  list: (projectId: string) => ['schedules', projectId, 'list'] as const,
  listPaged: (projectId: string, limit: number, offset: number) => ['schedules', projectId, 'list', limit, offset] as const,
  nextRuns: (projectId: string, cron: string) => ['schedules', projectId, 'next-runs', cron] as const,
  one: (projectId: string, id: string) => ['schedules', projectId, id] as const,
}

export function useSchedules() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: scheduleKeys.list(projectId),
    queryFn: () => api.listSchedules(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

/** Like `useSchedules`, but for a `limit`-paginated page — also returns `total`. */
export function useSchedulesPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: scheduleKeys.listPaged(projectId, limit, offset),
    queryFn: () => api.listSchedulesPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    ...backgroundPolling(5000),
  })
}

export function useSchedule(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: scheduleKeys.one(projectId, id),
    queryFn: () => api.getSchedule(projectId, id),
    enabled: !!projectId && !!id,
    ...backgroundPolling(5000),
  })
}

/** The next times the server would fire the expression being typed; idle while it is blank. */
export function useCronNextRuns(cron: string) {
  const projectId = useProjectId()
  const expression = useDebouncedValue(cron.trim())
  return useQuery({
    queryKey: scheduleKeys.nextRuns(projectId, expression),
    queryFn: () => api.getCronNextRuns(projectId, expression),
    enabled: !!projectId && !!expression,
    retry: false,
  })
}

/** The pipeline a schedule runs (see `schedulePipelineYaml`) and its template version, if any. */
export function useSchedulePipeline(schedule: Schedule | undefined) {
  const templateVersion = usePipeline(schedule?.template_version_id ?? '').data
  return { yaml: schedulePipelineYaml(schedule, templateVersion?.yaml), templateVersion }
}

export function useCreateSchedule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (opts: CreateScheduleOptions) => api.createSchedule(projectId, opts),
    onSuccess: () => qc.invalidateQueries({ queryKey: scheduleKeys.all(projectId) }),
  })
}

export function useDeleteSchedule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.deleteSchedule(projectId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: scheduleKeys.all(projectId) }),
  })
}

export function useToggleSchedule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      api.setScheduleEnabled(projectId, id, enabled),
    onSuccess: () => qc.invalidateQueries({ queryKey: scheduleKeys.all(projectId) }),
  })
}

export function useDeployTemplate() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ templateId, req }: { templateId: string; req: DeployTemplateRequest }) =>
      api.deployTemplate(projectId, templateId, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: scheduleKeys.all(projectId) }),
  })
}

/** Creates a run for every cron tick of a schedule in [from, to] (ISO timestamps). */
export function useBackfillSchedule() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, from, to }: { id: string; from: string; to: string }) =>
      api.backfillSchedule(projectId, id, from, to),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: runKeys.all(projectId) })
      void qc.invalidateQueries({ queryKey: scheduleKeys.all(projectId) })
    },
  })
}
