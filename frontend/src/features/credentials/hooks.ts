import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useProjectId } from '@/features/projects/context'
import * as api from './api'
import type {
  CreateCredentialRequest,
  PatchCredentialRequest,
  RotateCredentialRequest,
  TestCredentialRequest,
} from './types'

export const credentialKeys = {
  all: (projectId: string) => ['credentials', projectId] as const,
  list: (projectId: string, query: api.CredentialQuery) => ['credentials', projectId, 'list', query] as const,
  one: (projectId: string, name: string) => ['credentials', projectId, 'one', name] as const,
}

export function useCredential(name: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: credentialKeys.one(projectId, name),
    queryFn: () => api.getCredential(projectId, name),
    enabled: !!projectId && !!name,
  })
}

export function useCredentials(query: api.CredentialQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: credentialKeys.list(projectId, query),
    queryFn: () => api.listCredentials(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
  })
}

export function useCreateCredential() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateCredentialRequest) => api.createCredential(projectId, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: credentialKeys.all(projectId) }),
  })
}

export function useRotateCredential() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name, data }: { name: string; data: RotateCredentialRequest['data'] }) =>
      api.rotateCredential(projectId, name, { data }),
    onSuccess: () => qc.invalidateQueries({ queryKey: credentialKeys.all(projectId) }),
  })
}

export function usePatchCredential() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name, patch }: { name: string; patch: PatchCredentialRequest }) =>
      api.patchCredential(projectId, name, patch),
    onSuccess: () => qc.invalidateQueries({ queryKey: credentialKeys.all(projectId) }),
  })
}

export function useTestCredential() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name, req }: { name: string; req: TestCredentialRequest }) =>
      api.testCredential(projectId, name, req),
    onSettled: () => qc.invalidateQueries({ queryKey: credentialKeys.all(projectId) }),
  })
}

export function useDeleteCredential() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.deleteCredential(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: credentialKeys.all(projectId) }),
  })
}

// ── System-scoped credential hooks (admin) ─────────────────────────────────────

export const systemCredentialKeys = {
  all: (memberId: string) => ['credentials', 'system', memberId] as const,
  list: (memberId: string) => ['credentials', 'system', memberId, 'list'] as const,
}

/** Member `memberId`'s system credentials; disabled until a Member is chosen. */
export function useSystemCredentials(memberId: string) {
  return useQuery({
    queryKey: systemCredentialKeys.list(memberId),
    queryFn: () => api.listSystemCredentials(memberId),
    enabled: !!memberId,
  })
}

export function useCreateSystemCredential(memberId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateCredentialRequest) => api.createSystemCredential(memberId, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: systemCredentialKeys.all(memberId) }),
  })
}

export function useDeleteSystemCredential(memberId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.deleteSystemCredential(memberId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: systemCredentialKeys.all(memberId) }),
  })
}
