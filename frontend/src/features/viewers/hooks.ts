import { useMutation } from '@tanstack/react-query'
import { useProjectId } from '@/features/projects/context'
import { openViewer } from './api'
import type { OpenViewerRequest } from './types'

export function useOpenViewer(runId: string, step: string, artifact: string) {
  const projectId = useProjectId()
  return useMutation({
    mutationFn: (req: OpenViewerRequest) =>
      openViewer(projectId, runId, step, artifact, req),
    onSuccess: (viewer) => {
      window.open(viewer.url, '_blank', 'noopener,noreferrer')
    },
  })
}
