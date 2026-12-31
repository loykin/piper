export type { CreateServiceRequest, Service, ServiceHistory } from './types'

import type { CreateServiceRequest, Service, ServiceHistory } from './types'
import { projectApi, type ListQuery, type Paged } from '@/lib/api'

export async function listServices(projectId: string, query: ListQuery): Promise<Paged<Service>> {
  return projectApi(projectId).getPaged<Service>('/services', query)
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

export async function listServingHistory(projectId: string, query: ListQuery): Promise<Paged<ServiceHistory>> {
  return projectApi(projectId).getPaged<ServiceHistory>('/services/history', query)
}

/** Browser proxy URL of a service's own root; its `endpoint` is reachable only next to the runtime. */
export function servicePredictURL(projectId: string, name: string): string {
  return `/projects/${encodeURIComponent(projectId)}/services/predict/${encodeURIComponent(name)}/`
}

export function serviceLogsStreamURL(projectId: string, name: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/services/${encodeURIComponent(name)}/logs/stream`
}
