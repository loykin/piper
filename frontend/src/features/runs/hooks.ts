// runs feature hooks — React Query wrappers
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import * as api from './api'
import type { CreateSweepInput, LogLine, RunFilter } from './types'
import { stepsRefetchInterval } from './status'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling, backgroundPollingNotifications } from '@/lib/query'

export const runKeys = {
  all: (projectId: string) => ['runs', projectId] as const,
  list: (projectId: string, filter?: RunFilter) => ['runs', projectId, 'list', filter] as const,
  one: (projectId: string, id: string) => ['runs', projectId, id] as const,
  steps: (projectId: string, id: string) => ['runs', projectId, id, 'steps'] as const,
  metrics: (projectId: string, id: string) => ['runs', projectId, id, 'metrics'] as const,
  artifacts: (projectId: string, runId: string) => ['runs', projectId, runId, 'artifacts'] as const,
  statsCapabilities: (projectId: string) => ['runs', projectId, 'stats-capabilities'] as const,
  experiments: (projectId: string, name: string, limit: number, offset: number) => ['experiments', projectId, name, limit, offset] as const,
}

export function useExperimentsPaged(name: string, limit: number, offset: number) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.experiments(projectId, name, limit, offset),
    queryFn: () => api.listExperimentsPaged(projectId, name, limit, offset),
    enabled: !!projectId,
    placeholderData: prev => prev,
    ...backgroundPolling(5000),
  })
}

export function useStatsCapabilities() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.statsCapabilities(projectId),
    queryFn: () => api.getStatsCapabilities(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

export function useRuns(filter?: RunFilter) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.list(projectId, filter),
    queryFn: () => api.listRuns(projectId, filter),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

/** Like `useRuns`, but for a `filter.limit`-paginated page — also returns `total`. */
export function useRunsPaged(filter: RunFilter) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.list(projectId, filter),
    queryFn: () => api.listRunsPaged(projectId, filter),
    enabled: !!projectId,
    placeholderData: (prev) => prev,
    ...backgroundPolling(5000),
  })
}

export function useRun(id: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.one(projectId, id),
    queryFn: () => api.getRun(projectId, id),
    enabled: !!projectId && !!id,
    ...backgroundPolling(5000),
  })
}

/** Fetches `queryKey` once more when the run turns terminal: what its last step left comes with that. */
function useFetchWhenOver(runLive: boolean, queryKey: readonly unknown[]) {
  const qc = useQueryClient()
  const wasLive = useRef(runLive)
  useEffect(() => {
    if (wasLive.current && !runLive) void qc.invalidateQueries({ queryKey })
    wasLive.current = runLive
  }, [runLive, qc, queryKey])
}

/**
 * A run's steps, polled only while the run is live (`runLive`, from
 * isRunLive of the run's status). The run turning terminal triggers one
 * final fetch so the last step's status shows without a reload.
 */
export function useRunSteps(runId: string, runLive: boolean) {
  const projectId = useProjectId()
  const query = useQuery({
    queryKey: runKeys.steps(projectId, runId),
    queryFn: () => api.getRunSteps(projectId, runId),
    enabled: !!projectId && !!runId,
    refetchInterval: (q) => stepsRefetchInterval(runLive, q.state.data),
    ...backgroundPollingNotifications,
  })
  useFetchWhenOver(runLive, runKeys.steps(projectId, runId))
  return query
}

// Artifacts are uploaded as each step finishes, so a live run is polled like
// its status; the run reaching a terminal status triggers one final fetch so
// the last step's outputs appear without a reload.
export function useStepArtifacts(runId: string, stepId: string | null, live: boolean) {
  const projectId = useProjectId()
  const query = useQuery({
    queryKey: runKeys.artifacts(projectId, runId),
    queryFn: () => api.listArtifacts(projectId, runId),
    enabled: !!projectId && !!stepId,
    ...(live ? backgroundPolling(5000) : backgroundPollingNotifications),
  })
  useFetchWhenOver(live, runKeys.artifacts(projectId, runId))
  return query
}

/** A finished run's artifacts, step by step — for pickers such as the serving deploy form. */
export function useRunArtifacts(runId: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.artifacts(projectId, runId),
    queryFn: () => api.listArtifacts(projectId, runId),
    enabled: !!projectId && !!runId,
  })
}

/** A run's metrics, polled while the run is live, as its artifacts are. */
export function useRunMetrics(runId: string, live: boolean) {
  const projectId = useProjectId()
  const query = useQuery({
    queryKey: runKeys.metrics(projectId, runId),
    queryFn: () => api.getRunMetrics(projectId, runId),
    enabled: !!projectId && !!runId,
    ...(live ? backgroundPolling(5000) : backgroundPollingNotifications),
  })
  useFetchWhenOver(live, runKeys.metrics(projectId, runId))
  return query
}

export function useCancelRun() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.cancelRun(projectId, id),
    onSuccess: (_data, id) => qc.invalidateQueries({ queryKey: runKeys.one(projectId, id) }),
  })
}

export function useRerunRun() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.rerunRun(projectId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: runKeys.all(projectId) }),
  })
}

/** Continues a failed run; its status, steps and artifacts are read again. */
export function useRetryRun() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.retryRun(projectId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: runKeys.all(projectId) }),
  })
}

export function useCreateSweep() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateSweepInput) => api.createSweep(projectId, req),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: runKeys.all(projectId) })
      void qc.invalidateQueries({ queryKey: ['experiments', projectId] })
    },
  })
}

// Streaming log hook using SSE. The stream ends with the run, so a new attempt
// of the step (`attempts`) opens a new one.
export function useRunLogs(runId: string, stepId: string | null, attempts: number | undefined) {
  const projectId = useProjectId()
  const [lines, setLines] = useState<LogLine[]>([])
  const [done, setDone] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    setLines([])
    setDone(false)
    setError(null)
    if (!stepId || !projectId) return

    let closed = false
    let cursor = ''
    let es: EventSource | null = null
    let retry: ReturnType<typeof setTimeout> | null = null
    const connect = () => {
      if (closed) return
      es = new EventSource(api.runLogsStreamURL(projectId, runId, stepId, cursor))
      es.onopen = () => setError(null)
      es.onmessage = (ev) => {
        if (ev.lastEventId) cursor = ev.lastEventId
        try {
          const line = JSON.parse(ev.data as string) as LogLine
          setLines(prev => [...prev, line])
        } catch {
          return // skip a malformed log line; the stream carries on
        }
      }
      es.addEventListener('done', () => { setDone(true); es?.close() })
      es.addEventListener('stats_error', (event) => {
        try {
          const payload = JSON.parse((event as MessageEvent<string>).data) as { message?: string }
          setError(payload.message ?? 'The statistics backend is unavailable.')
        } catch {
          setError('The statistics backend is unavailable.')
        }
        es?.close()
        retry = setTimeout(connect, 2000)
      })
      es.onerror = () => setError(prev => prev ?? 'The log stream was disconnected.')
    }
    connect()
    return () => { closed = true; es?.close(); if (retry) clearTimeout(retry) }
  }, [projectId, runId, stepId, attempts])

  return { lines, done, error }
}
