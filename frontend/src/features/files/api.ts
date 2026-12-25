import type { FileEntry } from './types'
import { ApiError, encodePath, projectApi, type Paged } from '@/lib/api'
import { errorMessage } from '@/lib/format'

export async function listFilesPaged(projectId: string, folder: string, limit: number, offset: number): Promise<Paged<FileEntry>> {
  const params = new URLSearchParams({ prefix: folder, limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<FileEntry>(`/files?${params.toString()}`)
}

export function fileURL(projectId: string, path: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/files/${encodePath(path)}`
}

/**
 * Deletes every path it can, then throws one error naming those the server
 * refused. A path that is already gone counts as deleted, so the same call
 * can be repeated after the cause is fixed.
 */
export async function deleteFiles(projectId: string, paths: string[]): Promise<void> {
  const refused: string[] = []
  for (const path of paths) {
    try {
      await projectApi(projectId).delete(`/files/${encodePath(path)}`)
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) continue
      refused.push(paths.length === 1 ? errorMessage(e) : `${path}: ${errorMessage(e)}`)
    }
  }
  if (refused.length > 0) throw new Error(refused.join('\n'))
}
