import type { User } from '@/features/access/types'

/** The signed-in account, the same schema as in the Users list. */
export type AuthUser = User

export interface AuthCapabilities {
  authentication: boolean
  login_routes: boolean
  login_mode: '' | 'password' | 'redirect'
  login_url: string
  /** People can ask for an account on the sign-in page. */
  sign_up: boolean
  user_directory: boolean
  user_management: boolean
  project_member_management: boolean
  /** Users can create agent tokens for the MCP endpoint. */
  agent_tokens: boolean
  /** The Home serves its federation directory (/api/system/federation/…). */
  federation: boolean
}

/** Body of GET /api/auth/bootstrap-status. */
export interface BootstrapStatus {
  required: boolean
}

/** Body of a successful login or refresh. */
export interface SessionUser {
  user: AuthUser
}

export interface LoginRequest {
  username: string
  password: string
}

export interface ChangePasswordRequest {
  current_password: string
  new_password: string
}
