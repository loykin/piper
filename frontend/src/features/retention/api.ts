import { projectApi } from '@/lib/api'
import type { PutRetentionRequest, Retention, RetentionPreview } from './types'

export async function getRetention(projectId: string): Promise<Retention> {
  return projectApi(projectId).get<Retention>('/retention')
}

export async function putRetention(projectId: string, req: PutRetentionRequest): Promise<Retention> {
  return projectApi(projectId).put<Retention>('/retention', req)
}

export async function previewRetention(projectId: string, { files_days, run_days }: PutRetentionRequest): Promise<RetentionPreview> {
  const query = new URLSearchParams()
  if (files_days !== null) query.set('files_days', String(files_days))
  if (run_days !== null) query.set('run_days', String(run_days))
  return projectApi(projectId).get<RetentionPreview>(`/retention/preview?${query}`)
}
