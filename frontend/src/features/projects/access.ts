import { useCallback } from 'react'
import type { ProjectRole } from '@/features/access/types'
import { useProjectContext } from '@/features/projects/context'
import { PROJECT_OPERATION_ROLES, type ProjectOperation } from '@/lib/projectRoles.gen'

const RANK: Record<ProjectRole, number> = { viewer: 1, member: 2, admin: 3 }

/** The minimum role the server enforces for an operation (from openapi.yaml). */
export function requiredRole(op: ProjectOperation): ProjectRole {
  return PROJECT_OPERATION_ROLES[op]
}

/** Whether `role` may perform `op`; no role (not a member) may perform nothing. */
export function roleAllows(role: ProjectRole | null, op: ProjectOperation): boolean {
  return role !== null && RANK[role] >= RANK[requiredRole(op)]
}

/**
 * The caller's role in the current project, as the server reports it on the
 * project list. `null` while the list loads or when the current project is
 * not in it.
 */
export function useProjectRole(): ProjectRole | null {
  const { projectId, projects } = useProjectContext()
  return projects.find(project => project.id === projectId)?.role ?? null
}

/** `can(op)`: whether the caller's role in the current project allows `op`. */
export function useCan(): (op: ProjectOperation) => boolean {
  const role = useProjectRole()
  return useCallback((op: ProjectOperation) => roleAllows(role, op), [role])
}
