export type { Upload, UploadDetail, UploadFile, UploadFileInput } from './types'

import type { Upload, UploadDetail, UploadFileInput } from './types'
import { projectApi, type Paged } from '@/lib/api'

/** Paginated upload listing — see `listNotebookVolumesPaged` for the shared shape. */
export async function listUploadsPaged(projectId: string, limit: number, offset: number): Promise<Paged<Upload>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  return projectApi(projectId).getPaged<Upload>(`/uploads?${params.toString()}`)
}

/** Every upload of the project (the ModelService source picker). */
export async function listUploads(projectId: string): Promise<Upload[]> {
  return projectApi(projectId).get<Upload[]>('/uploads')
}

export async function getUpload(projectId: string, name: string): Promise<UploadDetail> {
  return projectApi(projectId).get<UploadDetail>(`/uploads/${encodeURIComponent(name)}`)
}

/** A file path inside an upload: escape each segment, keep the slashes. */
function filePath(path: string): string {
  return path.split('/').map(encodeURIComponent).join('/')
}

export function uploadFileURL(projectId: string, name: string, path: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/uploads/${encodeURIComponent(name)}/files/${filePath(path)}`
}

export async function deleteUpload(projectId: string, name: string): Promise<void> {
  return projectApi(projectId).delete(`/uploads/${encodeURIComponent(name)}`)
}

// The server reads the name before the files, so it is appended first. Each
// file part's filename is its path inside the upload.
export async function createUpload(projectId: string, name: string, files: UploadFileInput[]): Promise<Upload> {
  const form = new FormData()
  form.append('name', name)
  for (const f of files) form.append('files', f.file, f.path)
  return projectApi(projectId).upload<Upload>('/uploads', form)
}
