import { projectApi, type ListQuery } from '@/lib/api'
import type { AgentRunRequest } from './types'

export function listRunRequests(projectId: string, query: ListQuery) {
  return projectApi(projectId).getPaged<AgentRunRequest>('/run-requests', query)
}

export function getRunRequest(projectId: string, id: string) {
  return projectApi(projectId).get<AgentRunRequest>(`/run-requests/${encodeURIComponent(id)}`)
}

export type RunRequestAction = 'approve' | 'deny' | 'cancel'

export function decideRunRequest(projectId: string, id: string, action: RunRequestAction) {
  return projectApi(projectId).post<AgentRunRequest>(`/run-requests/${encodeURIComponent(id)}/${action}`)
}
