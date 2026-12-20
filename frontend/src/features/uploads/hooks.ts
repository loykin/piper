import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'

export const uploadKeys = {
  uploadsAll: (projectId: string) => ['uploads', projectId] as const,
  uploadsPaged: (projectId: string, limit: number, offset: number) =>
    ['uploads', projectId, 'paged', limit, offset] as const,
  uploadsList: (projectId: string) => ['uploads', projectId, 'list'] as const,
  upload: (projectId: string, name: string) => ['uploads', projectId, 'detail', name] as const,
}

export function useUploadsPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: uploadKeys.uploadsPaged(projectId, limit, offset),
    queryFn: () => api.listUploadsPaged(projectId, limit, offset),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    // retry: false is load-bearing, not just "don't bother retrying a 5xx".
    // TanStack Query's retryer only skips its focus check on a query's very
    // first attempt (canStart, network-only); every *retry* additionally
    // requires focusManager.isFocused() (canContinue) before it's allowed to
    // fire — see @tanstack/query-core's retryer.ts. If the backing storage
    // backend is down and the tab isn't focused/visible at the moment a
    // retry would run (backgrounded tab, alt-tabbed away, an embedded
    // preview pane, a screenshot/automation tool), the retryer parks itself
    // in fetchStatus 'paused' waiting for a focus/online event that may
    // never come — the query never reaches status 'error', isError stays
    // false forever, and this list's QueryErrorNotice (wired to isError)
    // never renders, reproducing exactly the "loading skeleton forever, no
    // error banner" bug this hook exists to fix. The default retry:1 (see
    // main.tsx) does not protect against this — it just delays the same
    // hang by one retry cycle. Disabling retries here means every fetch
    // (initial load or the notice's manual onRetry) goes through canStart
    // only, so a failure always reaches status 'error' immediately,
    // regardless of tab focus. QueryErrorNotice's Retry button remains the
    // way to try again.
    retry: false,
  })
}

export function useUploads() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: uploadKeys.uploadsList(projectId),
    queryFn: () => api.listUploads(projectId),
    enabled: !!projectId,
  })
}

export function useUpload(name: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: uploadKeys.upload(projectId, name),
    queryFn: () => api.getUpload(projectId, name),
    enabled: !!projectId && !!name,
    // The file list reads the store; retry: false for the reason given on
    // useUploadsPaged (a failing store must reach status 'error').
    retry: false,
  })
}

export function useDeleteUpload() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.deleteUpload(projectId, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: uploadKeys.uploadsAll(projectId) }),
  })
}

export function useCreateUpload() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name, files }: { name: string; files: api.UploadFileInput[] }) =>
      api.createUpload(projectId, name, files),
    onSuccess: () => qc.invalidateQueries({ queryKey: uploadKeys.uploadsAll(projectId) }),
  })
}
