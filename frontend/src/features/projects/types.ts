import type { ProjectRole } from '@/features/access/types'

export interface Project {
  id: string
  name: string
  description: string
  owner_member_id: string
  /** The caller's role in this project, as the server enforces it. */
  role: ProjectRole
  created_at: string
  updated_at: string
}

export interface CreateProjectRequest {
  id: string
  name: string
  description?: string
  owner_member_id?: string
}
