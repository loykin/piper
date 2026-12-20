export interface AuthUser {
  id: string
  username: string
  system_admin: boolean
  disabled?: boolean
}

export interface AuthCapabilities {
  authentication: boolean
  login_routes: boolean
  login_mode: '' | 'password' | 'redirect'
  login_url: string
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
