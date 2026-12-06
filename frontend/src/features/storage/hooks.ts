import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import * as api from './api'
import { useProjectId } from '@/features/projects/context'
import { ApiError } from '@/lib/api'

export const storageKeys = {
  settings: (memberId: string) => ['storage', 'settings', memberId] as const,
  uploadsAll: (projectId: string) => ['storage', projectId, 'uploads'] as const,
  uploadsPaged: (projectId: string, limit: number, offset: number) =>
    ['storage', projectId, 'uploads', 'paged', limit, offset] as const,
  uploadsList: (projectId: string) => ['storage', projectId, 'uploads', 'list'] as const,
  upload: (projectId: string, name: string) => ['storage', projectId, 'uploads', 'detail', name] as const,
}

export function useStorageSettings(memberId: string) {
  return useQuery({
    queryKey: storageKeys.settings(memberId),
    queryFn: () => api.getStorageSettings(memberId),
    enabled: !!memberId,
    // 403 here means "not a system admin on this instance" — retrying can
    // never fix that, and unlike a transient 5xx it shouldn't eat a retry
    // budget or leave the query stuck retrying.
    retry: (failureCount, error) => !(error instanceof ApiError && error.status >= 400 && error.status < 500) && failureCount < 1,
  })
}

export function useUploadsPaged(limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: storageKeys.uploadsPaged(projectId, limit, offset),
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
    queryKey: storageKeys.uploadsList(projectId),
    queryFn: () => api.listUploads(projectId),
    enabled: !!projectId,
  })
}

export function useUpload(name: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: storageKeys.upload(projectId, name),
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
    onSuccess: () => qc.invalidateQueries({ queryKey: storageKeys.uploadsAll(projectId) }),
  })
}

export function useCreateUpload() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name, files }: { name: string; files: api.UploadFileInput[] }) =>
      api.createUpload(projectId, name, files),
    onSuccess: () => qc.invalidateQueries({ queryKey: storageKeys.uploadsAll(projectId) }),
  })
}
