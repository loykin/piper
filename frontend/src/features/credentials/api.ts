export type {
  Credential,
  CredentialKind,
  CreateCredentialRequest,
  RotateCredentialRequest,
  PatchCredentialRequest,
  TestCredentialRequest,
  TestCredentialResult,
} from './types'

import { api, projectApi, type Paged } from '@/lib/api'
import { memberSystemPath } from '@/features/federation/api'
import type {
  Credential,
  CreateCredentialRequest,
  PatchCredentialRequest,
  RotateCredentialRequest,
  TestCredentialRequest,
  TestCredentialResult,
} from './types'

export async function listCredentials(projectId: string): Promise<Credential[]> {
  return projectApi(projectId).getList<Credential>('/credentials')
}

/** Like `listCredentials`, but for a `limit`-paginated page — see `listServingPaged`. */
export async function listCredentialsPaged(projectId: string, limit: number, offset: number): Promise<Paged<Credential>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<Credential>(`/credentials?${params.toString()}`)
}

export async function getCredential(projectId: string, name: string): Promise<Credential> {
  return projectApi(projectId).get<Credential>(`/credentials/${encodeURIComponent(name)}`)
}

export async function createCredential(projectId: string, req: CreateCredentialRequest): Promise<Credential> {
  return projectApi(projectId).post<Credential>('/credentials', req)
}

export async function rotateCredential(projectId: string, name: string, req: RotateCredentialRequest): Promise<void> {
  return projectApi(projectId).post(`/credentials/${encodeURIComponent(name)}/rotate`, req)
}

export async function patchCredential(projectId: string, name: string, req: PatchCredentialRequest): Promise<Credential> {
  return projectApi(projectId).patch<Credential>(`/credentials/${encodeURIComponent(name)}`, req)
}

export async function testCredential(projectId: string, name: string, req: TestCredentialRequest): Promise<TestCredentialResult> {
  return projectApi(projectId).post<TestCredentialResult>(`/credentials/${encodeURIComponent(name)}/test`, req)
}

export async function deleteCredential(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).delete(`/credentials/${encodeURIComponent(name)}`)
}

// ── System-scoped (admin) ─────────────────────────────────────────────────────
// System credentials back a Member's own resources such as its
// artifact-storage s3 credential. Each Member keeps them under its reserved
// system project; the Home relays these calls to Member `memberId`.

function systemCredentialsPath(memberId: string, suffix = ''): string {
  return memberSystemPath(memberId, `/credentials${suffix}`)
}

export async function listSystemCredentials(memberId: string): Promise<Credential[]> {
  return api.getList<Credential>(systemCredentialsPath(memberId))
}

export async function createSystemCredential(memberId: string, req: CreateCredentialRequest): Promise<Credential> {
  return api.post<Credential>(systemCredentialsPath(memberId), req)
}

export async function deleteSystemCredential(memberId: string, name: string): Promise<void> {
  return api.delete(systemCredentialsPath(memberId, `/${encodeURIComponent(name)}`))
}
