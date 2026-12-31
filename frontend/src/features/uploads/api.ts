export type { Upload, UploadDetail, UploadFile, UploadFileInput } from './types'

import type { Upload, UploadDetail, UploadFileInput } from './types'
import { encodePath, projectApi, type ListQuery, type Paged } from '@/lib/api'

export async function listUploads(projectId: string, query: ListQuery): Promise<Paged<Upload>> {
  return projectApi(projectId).getPaged<Upload>('/uploads', query)
}

export async function getUpload(projectId: string, name: string): Promise<UploadDetail> {
  return projectApi(projectId).get<UploadDetail>(`/uploads/${encodeURIComponent(name)}`)
}

export function uploadFileURL(projectId: string, name: string, path: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/uploads/${encodeURIComponent(name)}/files/${encodePath(path)}`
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
