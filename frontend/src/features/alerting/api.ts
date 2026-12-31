import { projectApi, type ListQuery, type Paged } from '@/lib/api'
import type { AlertRule, CreateAlertRuleRequest, PatchAlertRuleRequest } from './types'

export async function listAlertRules(projectId: string, query: ListQuery): Promise<Paged<AlertRule>> {
  return projectApi(projectId).getPaged<AlertRule>('/alert-rules', query)
}

export function getAlertRule(projectId: string, id: string): Promise<AlertRule> {
  return projectApi(projectId).get<AlertRule>(`/alert-rules/${encodeURIComponent(id)}`)
}

export function createAlertRule(projectId: string, request: CreateAlertRuleRequest): Promise<AlertRule> {
  return projectApi(projectId).post<AlertRule>('/alert-rules', request)
}
export function patchAlertRule(projectId: string, id: string, request: PatchAlertRuleRequest): Promise<AlertRule> {
  return projectApi(projectId).patch<AlertRule>(`/alert-rules/${encodeURIComponent(id)}`, request)
}
export function deleteAlertRule(projectId: string, id: string): Promise<void> {
  return projectApi(projectId).delete(`/alert-rules/${encodeURIComponent(id)}`)
}
