import { projectApi } from '@/lib/api'
import type { AgentToken, AgentTokenCreated, CreateAgentTokenRequest } from './types'

export function listAgentTokens(projectId: string): Promise<AgentToken[]> {
  return projectApi(projectId).getList<AgentToken>('/agent-tokens')
}

export function createAgentToken(projectId: string, request: CreateAgentTokenRequest): Promise<AgentTokenCreated> {
  return projectApi(projectId).post<AgentTokenCreated>('/agent-tokens', request)
}

export function revokeAgentToken(projectId: string, id: string): Promise<void> {
  return projectApi(projectId).delete(`/agent-tokens/${encodeURIComponent(id)}`)
}
