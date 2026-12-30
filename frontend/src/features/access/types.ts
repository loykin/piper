export interface User {
  id: string
  username: string
  system_admin: boolean
  disabled: boolean
  /** Signed up and not approved by a system admin yet. */
  pending: boolean
  /** Somebody else chose the password; it is changed at the next sign-in. */
  must_change_password: boolean
}

export interface CreateUserRequest {
  username: string
  password: string
  system_admin: boolean
}

/** Body of PATCH /system/users/{id}: the fields to change. */
export interface UpdateUserRequest {
  system_admin?: boolean
  disabled?: boolean
}

export interface ResetPasswordRequest {
  password: string
}

export type ProjectRole = 'viewer' | 'member' | 'admin'

/**
 * Select items for a project role. Pass them as the Select's `items` so the
 * trigger shows "Admin", not the raw value "admin".
 */
export const PROJECT_ROLE_ITEMS: { value: ProjectRole; label: string }[] = [
  { value: 'viewer', label: 'Viewer' },
  { value: 'member', label: 'Member' },
  { value: 'admin', label: 'Admin' },
]

export interface MemberCandidate {
  username: string
}

/** Body of POST /members: the user is named by username (or user_id). */
export interface AddProjectMemberRequest {
  user_id?: string
  username?: string
  role: ProjectRole
}

/** Body of PATCH /members/{user_id}. */
export interface UpdateProjectMemberRequest {
  role: ProjectRole
}

// One project membership of a user (GET /api/system/users/{id}/memberships).
export interface UserMembership {
  project_id: string
  user_id: string
  role: ProjectRole
}

export interface ProjectMember {
  project_id: string
  user_id: string
  username?: string
  role: ProjectRole
}
