// schedules feature API
export type {
  Schedule, CreateScheduleOptions, DeployTemplateRequest, ScheduleCreated, PatchScheduleRequest,
  BackfillRequest, BackfillResponse, NextRuns,
} from './types'

import type {
  Schedule, CreateScheduleOptions, DeployTemplateRequest, ScheduleCreated, PatchScheduleRequest,
  BackfillRequest, BackfillResponse, NextRuns,
} from './types'
import { projectApi, type ListQuery, type Paged } from '@/lib/api'

export async function listSchedules(projectId: string, query: ListQuery): Promise<Paged<Schedule>> {
  return projectApi(projectId).getPaged<Schedule>('/schedules', query)
}

export async function getSchedule(projectId: string, id: string): Promise<Schedule> {
  return projectApi(projectId).get<Schedule>(`/schedules/${encodeURIComponent(id)}`)
}

/** When the server would fire `cron` next; a 400 names an expression it refuses. */
export async function getCronNextRuns(projectId: string, cron: string): Promise<NextRuns> {
  const params = new URLSearchParams({ cron })
  return projectApi(projectId).get<NextRuns>(`/schedules/next-runs?${params.toString()}`)
}

export async function createSchedule(
  projectId: string,
  options: CreateScheduleOptions,
): Promise<ScheduleCreated> {
  return projectApi(projectId).post<ScheduleCreated>('/schedules', options)
}

export async function setScheduleEnabled(
  projectId: string,
  id: string,
  enabled: boolean,
): Promise<void> {
  const body: PatchScheduleRequest = { enabled }
  return projectApi(projectId).patch(`/schedules/${encodeURIComponent(id)}`, body)
}

export async function deleteSchedule(projectId: string, id: string): Promise<void> {
  return projectApi(projectId).delete(`/schedules/${encodeURIComponent(id)}`)
}

export async function backfillSchedule(
  projectId: string,
  id: string,
  from: string,
  to: string,
): Promise<BackfillResponse> {
  const body: BackfillRequest = { from, to }
  return projectApi(projectId).post<BackfillResponse>(`/schedules/${encodeURIComponent(id)}/backfill`, body)
}

/** Creates a cron schedule bound to one pipeline template version. */
export async function deployTemplate(
  projectId: string,
  templateId: string,
  req: DeployTemplateRequest,
): Promise<Schedule> {
  const body: DeployTemplateRequest = { enabled: true, ...req }
  return projectApi(projectId).post<Schedule>(`/pipeline-templates/${encodeURIComponent(templateId)}/deploy`, body)
}
