import { api, projectApi, type ListQuery, type Paged } from '@/lib/api'
import type {
  AddProjectMemberRequest, CreateUserRequest, MemberCandidate, ProjectMember, ProjectRole,
  ResetPasswordRequest, UpdateProjectMemberRequest, UpdateUserRequest, User, UserMembership,
} from './types'

export interface UserQuery extends ListQuery {
  id?: readonly string[]
}

export async function listUsers(query: UserQuery): Promise<Paged<User>> {
  return api.getPaged<User>('/api/system/users', query)
}

export function getUser(id: string): Promise<User> {
  return api.get<User>(`/api/system/users/${encodeURIComponent(id)}`)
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

export interface MemberQuery extends ListQuery {
  user_id?: readonly string[]
}

export async function listMembers(projectId: string, query: MemberQuery): Promise<Paged<ProjectMember>> {
  return projectApi(projectId).getPaged<ProjectMember>('/members', query)
}

export function getMember(projectId: string, userId: string): Promise<ProjectMember> {
  return projectApi(projectId).get<ProjectMember>(`/members/${encodeURIComponent(userId)}`)
}

export async function listMemberCandidates(projectId: string, query: ListQuery): Promise<Paged<MemberCandidate>> {
  return projectApi(projectId).getPaged<MemberCandidate>('/members/candidates', query)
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
