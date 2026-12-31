// runs feature hooks — React Query wrappers
import { hashKey, useQueries, useQuery, useMutation, useQueryClient, type UseQueryResult } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import * as api from './api'
import type { CreateSweepInput, Run, RunQuery, RunTable, SaveExperimentChartsRequest, StepArtifacts } from './types'
import { isRunLive, stepsRefetchInterval } from './status'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling, backgroundPollingNotifications } from '@/lib/query'
import { ApiError, type ListQuery } from '@/lib/api'

const runQueryNotifications = [...backgroundPollingNotifications.notifyOnChangeProps, 'error' as const]

export const runKeys = {
  all: (projectId: string) => ['runs', projectId] as const,
  list: (projectId: string, query: RunQuery) => ['runs', projectId, 'list', query] as const,
  pipelines: (projectId: string, query: object) => ['runs', projectId, 'pipelines', query] as const,
  one: (projectId: string, id: string) => ['runs', projectId, id] as const,
  steps: (projectId: string, id: string) => ['runs', projectId, id, 'steps'] as const,
  metrics: (projectId: string, id: string) => ['runs', projectId, id, 'metrics', 'latest'] as const,
  metricHistory: (projectId: string, id: string) => ['runs', projectId, id, 'metrics', 'history'] as const,
  artifacts: (projectId: string, runId: string) => ['runs', projectId, runId, 'artifacts'] as const,
  table: (projectId: string, runId: string, file: string) => ['runs', projectId, runId, 'table', file] as const,
  experimentRuns: (projectId: string, name: string) => ['runs', projectId, 'experiment', name] as const,
  experimentMetrics: (projectId: string, name: string, runs: number, live: number) => ['runs', projectId, 'experiment', name, 'metrics', runs, live] as const,
  experimentCharts: (projectId: string, name: string) => ['experiment-charts', projectId, name] as const,
  experiments: (projectId: string, query: ListQuery) => ['experiments', projectId, query] as const,
}

export function useExperiments(query: ListQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.experiments(projectId, query),
    queryFn: () => api.listExperiments(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
    ...backgroundPolling(5000),
  })
}

export function useRuns(query: RunQuery) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.list(projectId, query),
    queryFn: () => api.listRuns(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
    ...backgroundPolling(5000),
  })
}

/** The names of the pipelines that have a run with `status`. */
export function useRunPipelines(query: ListQuery & { status?: Run['status'] }) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.pipelines(projectId, query),
    queryFn: () => api.listRunPipelines(projectId, query),
    enabled: !!projectId,
    placeholderData: prev => prev,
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

/** Fetch terminal results once more, tracking each query across row reordering. */
function useFetchWhenOver(queries: { live: boolean; queryKey: readonly unknown[] }[]) {
  const qc = useQueryClient()
  const previous = useRef(new Set<string>())
  useEffect(() => {
    const liveKeys = new Set<string>()
    for (const { live, queryKey } of queries) {
      const hash = hashKey(queryKey)
      if (live) liveKeys.add(hash)
      else if (previous.current.has(hash)) void qc.invalidateQueries({ queryKey })
    }
    previous.current = liveKeys
  }, [qc, queries])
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
  useFetchWhenOver([{ live: runLive, queryKey: runKeys.steps(projectId, runId) }])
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
  useFetchWhenOver([{ live, queryKey: runKeys.artifacts(projectId, runId) }])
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

export function useRunMetrics(id: string, live: boolean) {
  const projectId = useProjectId()
  useFetchWhenOver([{ live, queryKey: runKeys.metrics(projectId, id) }])
  return useQuery({
    queryKey: runKeys.metrics(projectId, id),
    queryFn: () => api.getLatestRunMetrics(projectId, id),
    enabled: !!projectId && !!id,
    ...(live ? backgroundPolling(5000) : backgroundPollingNotifications),
    notifyOnChangeProps: runQueryNotifications,
  })
}

/** The runs of an experiment, as many as its page compares; `total` counts them all. */
export function useExperimentRuns(experiment: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.experimentRuns(projectId, experiment),
    queryFn: () => api.listExperimentRuns(projectId, experiment),
    enabled: !!projectId,
    ...backgroundPolling(5000),
    notifyOnChangeProps: runQueryNotifications,
  })
}

/** The latest metrics of `runs`, polled while one is live and read once more when one is over or joins. */
export function useExperimentMetrics(experiment: string, runs: Run[]) {
  const projectId = useProjectId()
  const live = runs.filter(run => isRunLive(run.status)).length
  return useQuery({
    queryKey: runKeys.experimentMetrics(projectId, experiment, runs.length, live),
    queryFn: () => api.listExperimentMetrics(projectId, experiment),
    enabled: !!projectId && runs.length > 0,
    placeholderData: prev => prev,
    ...(live > 0 ? backgroundPolling(5000) : backgroundPollingNotifications),
    notifyOnChangeProps: runQueryNotifications,
  })
}

const combineHistory = (queries: UseQueryResult<Awaited<ReturnType<typeof api.getRunMetricHistory>>>[]) => ({
  data: queries.map(query => query.isSuccess ? query.data : undefined),
  failures: queries.filter(query => query.isError),
  pending: queries.some(query => query.isPending),
})

/** Every record of the runs' metrics. A step's records are stored when it ends, so a live run is asked seldom. */
export function useMetricHistories(runs: Run[]) {
  const projectId = useProjectId()
  useFetchWhenOver(runs.map(run => ({ live: isRunLive(run.status), queryKey: runKeys.metricHistory(projectId, run.id) })))
  return useQueries({
    queries: runs.map(run => ({
      queryKey: runKeys.metricHistory(projectId, run.id),
      queryFn: () => api.getRunMetricHistory(projectId, run.id),
      ...(isRunLive(run.status) ? backgroundPolling(15_000) : backgroundPollingNotifications),
      notifyOnChangeProps: runQueryNotifications,
    })),
    combine: combineHistory,
  })
}

const combineFiles = <T,>(queries: UseQueryResult<T>[]) => queries.map(({ data, error, isPending }) => ({ data, error, isPending }))

/** The same table of each run. A step's files are stored when it ends, so a live run is asked until it has one. */
export function useRunTables(runs: Run[], file: string) {
  const projectId = useProjectId()
  useFetchWhenOver(runs.map(run => ({ live: isRunLive(run.status), queryKey: runKeys.table(projectId, run.id, file) })))
  return useQueries({
    queries: runs.map(run => ({
      queryKey: runKeys.table(projectId, run.id, file),
      queryFn: () => api.getRunTable(projectId, run.id, file),
      staleTime: Infinity,
      refetchInterval: ({ state }: { state: { data?: RunTable } }) => isRunLive(run.status) && !state.data ? 15_000 : false,
      // What the server says of a file is the same the second time.
      retry: (failures: number, error: Error) => failures < 1 && !(error instanceof ApiError && error.status < 500),
    })),
    combine: combineFiles<RunTable>,
  })
}

/** What files each run kept. */
export function useRunsArtifacts(runs: Run[]) {
  const projectId = useProjectId()
  useFetchWhenOver(runs.map(run => ({ live: isRunLive(run.status), queryKey: runKeys.artifacts(projectId, run.id) })))
  return useQueries({
    queries: runs.map(run => ({
      queryKey: runKeys.artifacts(projectId, run.id),
      queryFn: () => api.listArtifacts(projectId, run.id),
    })),
    combine: combineFiles<StepArtifacts[]>,
  })
}

export function useRenameRun() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, name }: { id: string; name: string }) => api.patchRun(projectId, id, { name }),
    onSuccess: () => qc.invalidateQueries({ queryKey: runKeys.all(projectId) }),
  })
}

export function useKeepRun() {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, keep }: { id: string; keep: boolean }) => api.patchRun(projectId, id, { keep }),
    onSuccess: () => qc.invalidateQueries({ queryKey: runKeys.all(projectId) }),
  })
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

export function useExperimentCharts(experiment: string) {
  const projectId = useProjectId()
  return useQuery({
    queryKey: runKeys.experimentCharts(projectId, experiment),
    queryFn: () => api.getExperimentCharts(projectId, experiment),
    enabled: !!projectId,
  })
}

export function useSaveExperimentCharts(experiment: string) {
  const projectId = useProjectId()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: SaveExperimentChartsRequest) => api.saveExperimentCharts(projectId, experiment, body),
    onSuccess: saved => qc.setQueryData(runKeys.experimentCharts(projectId, experiment), saved),
    // Refused over what somebody else saved: read that, so that saving again is a choice.
    onError: error => {
      if (error instanceof ApiError && error.status === 409) return qc.invalidateQueries({ queryKey: runKeys.experimentCharts(projectId, experiment) })
    },
  })
}
