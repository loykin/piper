export type {
  PipelineTemplate, CreatePipelineRequest, TriggerRunRequest,
} from './types'

import type {
  PipelineTemplate, CreatePipelineRequest, TriggerRunRequest,
} from './types'
import type { RunCreated } from '@/features/runs/types'
import { projectApi, type ListQuery, type Paged } from '@/lib/api'

export interface PipelineQuery extends ListQuery {
  /** Exactly this name: its versions. */
  name?: string
  /** Only the newest version of each name. */
  latest?: boolean
}

export async function listPipelines(projectId: string, query: PipelineQuery): Promise<Paged<PipelineTemplate>> {
  return projectApi(projectId).getPaged<PipelineTemplate>('/pipeline-templates', query)
}

export async function createPipeline(
  projectId: string,
  req: CreatePipelineRequest,
): Promise<PipelineTemplate> {
  return projectApi(projectId).post<PipelineTemplate>('/pipeline-templates', req)
}

export async function getPipeline(projectId: string, id: string): Promise<PipelineTemplate> {
  return projectApi(projectId).get<PipelineTemplate>(`/pipeline-templates/${encodeURIComponent(id)}`)
}

export async function deletePipeline(projectId: string, id: string): Promise<void> {
  return projectApi(projectId).delete(`/pipeline-templates/${encodeURIComponent(id)}`)
}

export async function runPipeline(
  projectId: string,
  id: string,
  req?: TriggerRunRequest,
): Promise<RunCreated> {
  return projectApi(projectId).post<RunCreated>(`/pipeline-templates/${encodeURIComponent(id)}/run`, req ?? {})
}

