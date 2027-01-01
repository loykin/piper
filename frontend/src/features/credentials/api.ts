export type {
  Credential,
  CredentialKind,
  CreateCredentialRequest,
  RotateCredentialRequest,
  PatchCredentialRequest,
  TestCredentialRequest,
  TestCredentialResult,
} from './types'

import { projectApi, type ListQuery, type Paged } from '@/lib/api'
import type {
  Credential,
  CredentialKind,
  CreateCredentialRequest,
  PatchCredentialRequest,
  RotateCredentialRequest,
  TestCredentialRequest,
  TestCredentialResult,
} from './types'

export interface CredentialQuery extends ListQuery {
  kind?: CredentialKind
}

export async function listCredentials(projectId: string, query: CredentialQuery): Promise<Paged<Credential>> {
  return projectApi(projectId).getPaged<Credential>('/credentials', query)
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
