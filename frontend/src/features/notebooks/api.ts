// notebooks feature API
export type {
  CreateNotebookRequest, NotebookServer, NotebookVolume, NotebookHistory,
} from './types'

import type { CreateNotebookRequest, NotebookServer, NotebookVolume, NotebookHistory } from './types'
import { ApiError, projectApi, type Paged } from '@/lib/api'

export async function listNotebooks(projectId: string): Promise<NotebookServer[]> {
  return projectApi(projectId).getList<NotebookServer>('/notebooks')
}

export async function listNotebooksPaged(projectId: string, limit: number, offset: number): Promise<Paged<NotebookServer>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<NotebookServer>(`/notebooks?${params.toString()}`)
}

export async function getNotebook(projectId: string, name: string): Promise<NotebookServer> {
  return projectApi(projectId).get<NotebookServer>(`/notebooks/${encodeURIComponent(name)}`)
}

export async function createNotebook(
  projectId: string,
  yaml: string,
  volumeId?: string,
): Promise<NotebookServer> {
  const body: CreateNotebookRequest = { yaml, ...(volumeId ? { volume_id: volumeId } : {}) }
  return projectApi(projectId).post<NotebookServer>('/notebooks', body)
}

export async function stopNotebook(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).post(`/notebooks/${encodeURIComponent(name)}/stop`)
}

export async function startNotebook(projectId: string, name: string): Promise<NotebookServer> {
  return projectApi(projectId).post<NotebookServer>(`/notebooks/${encodeURIComponent(name)}/start`)
}

export async function deleteNotebook(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).delete(`/notebooks/${encodeURIComponent(name)}`)
}

/** One page of ended server runs whose name contains `name` (filtered by the server). */
export async function listNotebookHistoryPaged(projectId: string, name: string, limit: number, offset: number): Promise<Paged<NotebookHistory>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  if (name) params.set('name', name)
  return projectApi(projectId).getPaged<NotebookHistory>(`/notebooks/history?${params.toString()}`)
}

/** Browser proxy URL for opening a notebook in the browser. */
export function notebookProxyURL(projectId: string, name: string): string {
  return `/projects/${encodeURIComponent(projectId)}/notebooks/${encodeURIComponent(name)}/proxy/lab/`
}

export async function listNotebookVolumes(projectId: string): Promise<NotebookVolume[]> {
  return projectApi(projectId).getList<NotebookVolume>('/notebook-volumes')
}

/** Like `listNotebookVolumes`, but for a `limit`-paginated page — see `listServingPaged`. */
export async function listNotebookVolumesPaged(projectId: string, limit: number, offset: number): Promise<Paged<NotebookVolume>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<NotebookVolume>(`/notebook-volumes?${params.toString()}`)
}

export type VolumeFilesResult = {
  files: string[]
  truncated: boolean
  state: 'ready' | 'unavailable'
}

/**
 * Lists a volume's files. A 409 (volume unavailable) is an expected state, not
 * an error; any other failure — and a body that isn't a JSON array — throws.
 */
export async function listVolumeFiles(
  projectId: string,
  volumeId: string,
  ext?: string,
): Promise<VolumeFilesResult> {
  const path = ext
    ? `/notebook-volumes/${encodeURIComponent(volumeId)}/files?ext=${encodeURIComponent(ext)}`
    : `/notebook-volumes/${encodeURIComponent(volumeId)}/files`
  try {
    const { items, headers } = await projectApi(projectId).getListWithHeaders<string>(path)
    return { files: items, truncated: headers.get('X-Piper-Files-Truncated') === 'true', state: 'ready' }
  } catch (err) {
    if (err instanceof ApiError && err.status === 409) return { files: [], truncated: false, state: 'unavailable' }
    throw err
  }
}

/** The source of the code cells with `tag` in a notebook of the volume. */
export async function listNotebookCells(projectId: string, volumeId: string, path: string, tag: string): Promise<string[]> {
  const params = new URLSearchParams({ path, tag })
  const cells = await projectApi(projectId).getList<{ source: string }>(`/notebook-volumes/${encodeURIComponent(volumeId)}/notebook-cells?${params.toString()}`)
  return cells.map(cell => cell.source)
}

export async function purgeNotebookVolume(projectId: string, id: string): Promise<void> {
  return projectApi(projectId).delete(`/notebook-volumes/${encodeURIComponent(id)}`)
}

export function notebookLogsStreamURL(projectId: string, name: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/notebooks/${encodeURIComponent(name)}/logs/stream`
}
