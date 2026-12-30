import { api, projectApi, type Paged } from '@/lib/api'
import type {
  AddProjectMemberRequest, CreateUserRequest, MemberCandidate, ProjectMember, ProjectRole,
  ResetPasswordRequest, UpdateProjectMemberRequest, UpdateUserRequest, User, UserMembership,
} from './types'

export async function listUsers(): Promise<User[]> {
  return api.getList<User>('/api/system/users')
}

/**
 * Like `listUsers`, but for a `limit`-paginated page — also returns the
 * total row count, read from the `X-Total-Count` response header the server
 * only sets when a limit was sent.
 */
export async function listUsersPaged(limit: number, offset: number): Promise<Paged<User>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return api.getPaged<User>(`/api/system/users?${params.toString()}`)
}

export function createUser(request: CreateUserRequest): Promise<User> {
  return api.post<User>('/api/system/users', request)
}

export function deleteUser(id: string): Promise<void> {
  return api.delete(`/api/system/users/${encodeURIComponent(id)}`)
}

export function updateUser(id: string, request: UpdateUserRequest): Promise<User> {
  return api.patch<User>(`/api/system/users/${encodeURIComponent(id)}`, request)
}

export function approveUser(id: string): Promise<User> {
  return api.post<User>(`/api/system/users/${encodeURIComponent(id)}/approve`)
}

export function resetPassword(id: string, request: ResetPasswordRequest): Promise<void> {
  return api.post<void>(`/api/system/users/${encodeURIComponent(id)}/reset-password`, request)
}

export async function listUserMemberships(userId: string): Promise<UserMembership[]> {
  return api.getList<UserMembership>(`/api/system/users/${encodeURIComponent(userId)}/memberships`)
}

export async function listMembers(projectId: string): Promise<ProjectMember[]> {
  return projectApi(projectId).getList<ProjectMember>('/members')
}

/** Like `listMembers`, but for a `limit`-paginated page — see `listUsersPaged`. */
export async function listMembersPaged(projectId: string, limit: number, offset: number): Promise<Paged<ProjectMember>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<ProjectMember>(`/members?${params.toString()}`)
}

export async function listMemberCandidates(projectId: string): Promise<MemberCandidate[]> {
  return projectApi(projectId).getList<MemberCandidate>('/members/candidates')
}

export function addMember(projectId: string, username: string, role: ProjectRole): Promise<ProjectMember> {
  const body: AddProjectMemberRequest = { username, role }
  return projectApi(projectId).post<ProjectMember>('/members', body)
}

export function updateMember(projectId: string, userId: string, role: ProjectRole): Promise<ProjectMember> {
  const body: UpdateProjectMemberRequest = { role }
  return projectApi(projectId).patch<ProjectMember>(`/members/${encodeURIComponent(userId)}`, body)
}

export function removeMember(projectId: string, userId: string): Promise<void> {
  return projectApi(projectId).delete(`/members/${encodeURIComponent(userId)}`)
}
