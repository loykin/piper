import type { CreateTensorBoardRequest, TensorBoard } from './types'
import { projectApi, type Paged } from '@/lib/api'

const path = (name: string) => `/tensorboards/${encodeURIComponent(name)}`

export async function listTensorBoardsPaged(projectId: string, limit: number, offset: number): Promise<Paged<TensorBoard>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<TensorBoard>(`/tensorboards?${params.toString()}`)
}

export async function getTensorBoard(projectId: string, name: string): Promise<TensorBoard> {
  return projectApi(projectId).get<TensorBoard>(path(name))
}

export async function startTensorBoard(projectId: string, yaml: string): Promise<TensorBoard> {
  const body: CreateTensorBoardRequest = { yaml }
  return projectApi(projectId).post<TensorBoard>('/tensorboards', body)
}

export async function deleteTensorBoard(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).delete(path(name))
}

export async function restartTensorBoard(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).post(`${path(name)}/restart`)
}

/** The page itself, through the server; its `endpoint` is reachable only next to the runtime. */
export function tensorBoardURL(projectId: string, name: string): string {
  return `/projects/${encodeURIComponent(projectId)}${path(name)}/proxy/`
}

export function tensorBoardLogsStreamURL(projectId: string, name: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}${path(name)}/logs/stream`
}
