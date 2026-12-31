import type { FileEntry } from './types'
import { ApiError, encodePath, projectApi, type ListQuery, type Paged } from '@/lib/api'
import { errorMessage } from '@/lib/format'

export interface FileQuery extends ListQuery {
  /** The folder: '' or ending in "/". */
  prefix: string
}

/** One page of what is in a folder, folders first. */
export async function listFiles(projectId: string, query: FileQuery): Promise<Paged<FileEntry>> {
  return projectApi(projectId).getPaged<FileEntry>('/files', query)
}

export function fileURL(projectId: string, path: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/files/${encodePath(path)}`
}

/** Stores each file in `folder` ('' or ending in "/"), replacing one of the same name. */
export async function uploadFiles(projectId: string, folder: string, files: File[]): Promise<void> {
  for (const file of files) await projectApi(projectId).putFile(`/files/${encodePath(folder + file.name)}`, file)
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
