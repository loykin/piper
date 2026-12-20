import { projectApi } from '@/lib/api'
import type { Viewer, OpenViewerRequest } from './types'

export async function openViewer(
  projectId: string,
  runId: string,
  step: string,
  artifact: string,
  req: OpenViewerRequest,
): Promise<Viewer> {
  return projectApi(projectId).post<Viewer>(
    `/runs/${encodeURIComponent(runId)}/artifacts/${encodeURIComponent(step)}/${encodeURIComponent(artifact)}/view`,
    req,
  )
}
