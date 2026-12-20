import type { ProjectRole } from '@/features/access/types'

export interface Project {
  id: string
  name: string
  description: string
  owner_member_id: string
  /** The caller's role in this project, as the server enforces it. */
  role: ProjectRole
  /**
   * The caller's own membership role, null when not a member. It differs
   * from `role` for a system admin; it bounds what the caller holds in
   * their own name (agent tokens).
   */
  membership_role: ProjectRole | null
  created_at: string
  updated_at: string
}

export interface CreateProjectRequest {
  id: string
  name: string
  description?: string
  owner_member_id?: string
}
