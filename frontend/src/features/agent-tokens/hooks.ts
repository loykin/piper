import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useProjectId } from '@/features/projects/context'
import { createAgentToken, listAgentTokens, revokeAgentToken } from './api'
import type { CreateAgentTokenRequest } from './types'

export const agentTokenKeys = {
  list: (projectId: string) => ['agent-tokens', projectId] as const,
}

/**
 * The project's agent tokens the caller may see (all for an admin, their own
 * otherwise). Call only where the server issues tokens (the Agent Access
 * Connect tab checks the capability through nav.ts).
 */
export function useAgentTokens() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: agentTokenKeys.list(projectId),
    queryFn: () => listAgentTokens(projectId),
    enabled: !!projectId,
  })
}

/**
 * Creates a token. The response carries the secret, so the mutation is
 * dropped from the mutation cache as soon as the create page unmounts
 * (`gcTime: 0`): the secret lives only in that page's state.
 */
export function useCreateAgentToken() {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (request: CreateAgentTokenRequest) => createAgentToken(projectId, request),
    gcTime: 0,
    onSuccess: () => client.invalidateQueries({ queryKey: agentTokenKeys.list(projectId) }),
  })
}

export function useRevokeAgentToken() {
  const projectId = useProjectId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => revokeAgentToken(projectId, id),
    onSuccess: () => client.invalidateQueries({ queryKey: agentTokenKeys.list(projectId) }),
  })
}
