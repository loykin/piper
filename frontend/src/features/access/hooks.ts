import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { authKeys, useAuth } from '@/features/auth/context'
import { useProjectId } from '@/features/projects/context'
import { errorMessage } from '@/lib/format'
import { projectKeys } from '@/features/projects/hooks'
import {
  addMember, approveUser, createUser, deleteUser, listMemberCandidates, listMembers, listMembersPaged,
  listUserMemberships, listUsers, listUsersPaged,
  removeMember, resetPassword, updateMember, updateUser,
} from './api'
import type { CreateUserRequest, ProjectRole, UpdateUserRequest, User } from './types'

export const accessKeys = {
  users: () => ['access', 'users'] as const,
  usersPaged: (limit: number, offset: number) => ['access', 'users', 'paged', limit, offset] as const,
  userMemberships: (userId: string) => ['access', 'users', userId, 'memberships'] as const,
  members: (projectId: string) => ['access', projectId, 'members'] as const,
  membersPaged: (projectId: string, limit: number, offset: number) => ['access', projectId, 'members', 'paged', limit, offset] as const,
  memberCandidates: (projectId: string) => ['access', projectId, 'member-candidates'] as const,
}

export function useUsers(enabled = true) {
  return useQuery({ queryKey: accessKeys.users(), queryFn: listUsers, enabled })
}

/** Like `useUsers`, but for a `limit`-paginated page — also returns `total`. */
export function useUsersPaged(limit: number, offset: number) {
  return useQuery({
    queryKey: accessKeys.usersPaged(limit, offset),
    queryFn: () => listUsersPaged(limit, offset),
    placeholderData: (prev) => prev,
  })
}

export function useCreateUser() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (request: CreateUserRequest) => createUser(request),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: accessKeys.users() }),
  })
}

export function useDeleteUser() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: deleteUser,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: accessKeys.users() }),
  })
}

export function useUpdateUser() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, ...request }: { id: string } & UpdateUserRequest) => updateUser(id, request),
    // authKeys.me too: an admin can change their own account.
    onSuccess: () => Promise.all([
      queryClient.invalidateQueries({ queryKey: accessKeys.users() }),
      queryClient.invalidateQueries({ queryKey: authKeys.me() }),
    ]),
  })
}

/**
 * Lets a user who signed up in, as a member of `project` when one is given.
 * The approval comes first: when only adding them fails, they are in and the
 * error says what is left to do.
 */
export function useApproveUser() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async ({ user, project, role }: { user: User, project: string, role: ProjectRole }) => {
      await approveUser(user.id)
      if (!project) return
      try {
        await addMember(project, user.username, role)
      } catch (cause) {
        throw new Error(`${user.username} is approved, but was not added to ${project}: ${errorMessage(cause)}`, { cause })
      }
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['access'] }),
  })
}

export function useResetPassword() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, password }: { id: string, password: string }) => resetPassword(id, { password }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: accessKeys.users() }),
  })
}

export function useUserMemberships(userId: string) {
  return useQuery({
    queryKey: accessKeys.userMemberships(userId),
    queryFn: () => listUserMemberships(userId),
    enabled: !!userId,
  })
}

export function useMembers() {
  const projectId = useProjectId()
  // Servers without member management (trusted mode) don't register the
  // members API at all — don't fire a request that can only 404.
  const { capabilities } = useAuth()
  return useQuery({
    queryKey: accessKeys.members(projectId),
    queryFn: () => listMembers(projectId),
    enabled: !!projectId && capabilities?.project_member_management === true,
  })
}

/** Like `useMembers`, but for a `limit`-paginated page — also returns `total`. */
export function useMembersPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: accessKeys.membersPaged(projectId, limit, offset),
    queryFn: () => listMembersPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
  })
}

export function useMemberCandidates() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: accessKeys.memberCandidates(projectId),
    queryFn: () => listMemberCandidates(projectId),
    enabled: !!projectId,
  })
}

/**
 * A change to who is in the project. The member list, who can still be added,
 * and the project list, which carries the caller's own role, all follow it.
 */
function useMembershipMutation<Variables, Result>(change: (projectId: string, variables: Variables) => Promise<Result>) {
  const projectId = useProjectId()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (variables: Variables) => change(projectId, variables),
    onSuccess: () => Promise.all([
      queryClient.invalidateQueries({ queryKey: accessKeys.members(projectId) }),
      queryClient.invalidateQueries({ queryKey: accessKeys.memberCandidates(projectId) }),
      queryClient.invalidateQueries({ queryKey: projectKeys.list() }),
    ]),
  })
}

export function useAddMember() {
  return useMembershipMutation((projectId, { username, role }: { username: string, role: ProjectRole }) => addMember(projectId, username, role))
}

export function useUpdateMember() {
  return useMembershipMutation((projectId, { userId, role }: { userId: string, role: ProjectRole }) => updateMember(projectId, userId, role))
}

export function useRemoveMember() {
  return useMembershipMutation((projectId, userId: string) => removeMember(projectId, userId))
}
