export type { CreateServiceRequest, Service, ServiceHistory } from './types'

import type { CreateServiceRequest, Service, ServiceHistory } from './types'
import { projectApi, type Paged } from '@/lib/api'

export async function listServing(projectId: string): Promise<Service[]> {
  return projectApi(projectId).getList<Service>('/services')
}

/**
 * Like `listServing`, but for a `limit`-paginated page — also returns the
 * total row count matching the filter (ignoring limit/offset), read from the
 * `X-Total-Count` response header the server only sets when a limit was sent.
 */
export async function listServingPaged(projectId: string, limit: number, offset: number): Promise<Paged<Service>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<Service>(`/services?${params.toString()}`)
}

export async function getServing(projectId: string, name: string): Promise<Service> {
  return projectApi(projectId).get<Service>(`/services/${encodeURIComponent(name)}`)
}

/** Deploys `yaml`. A name in use answers 409 unless `replace` is set. */
export async function createServing(projectId: string, yaml: string, replace: boolean): Promise<Service> {
  const body: CreateServiceRequest = { yaml }
  return projectApi(projectId).post<Service>(`/services${replace ? '?replace=true' : ''}`, body)
}

export async function deleteServing(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).delete(`/services/${encodeURIComponent(name)}`)
}

export async function restartServing(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).post(`/services/${encodeURIComponent(name)}/restart`)
}

/** One page of ended deployments whose name contains `name` (filtered by the server). */
export async function listServingHistoryPaged(projectId: string, name: string, limit: number, offset: number): Promise<Paged<ServiceHistory>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  if (name) params.set('name', name)
  return projectApi(projectId).getPaged<ServiceHistory>(`/services/history?${params.toString()}`)
}

/** Browser proxy URL of a service's own root; its `endpoint` is reachable only next to the runtime. */
export function servicePredictURL(projectId: string, name: string): string {
  return `/projects/${encodeURIComponent(projectId)}/services/predict/${encodeURIComponent(name)}/`
}

export function serviceLogsStreamURL(projectId: string, name: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/services/${encodeURIComponent(name)}/logs/stream`
}
