import type { ProjectRole } from '@/features/access/types'

/** An agent token, without its secret (GET /agent-tokens). */
export interface AgentToken {
  id: string
  name: string
  role: ProjectRole
  /** The first characters after `piper_agent_`, for recognizing the token. */
  display_prefix: string
  user_id: string
  username: string
  created_at: string
  expires_at: string
  last_used_at: string | null
  expired: boolean
}

/** Body of POST /agent-tokens. `expires_in_days` omitted → the server's default. */
export interface CreateAgentTokenRequest {
  name: string
  role: ProjectRole
  expires_in_days?: number
}

/** The 201 of POST /agent-tokens: the only response that carries the secret. */
export interface AgentTokenCreated {
  agent_token: AgentToken
  secret: string
}
