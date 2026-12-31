// runs feature API
export type {
  Run, RunDetail, Step,
  ArtifactFile, ArtifactEntry, StepArtifacts, RunFilter,
  CreateSweepInput, SweepRequest, SweepResponse, ExperimentSummary, RunMetric, RunMetrics, RunTable,
} from './types'

import type {
  PatchRunRequest, Run, RunCreated, RunDetail, RunStatus, Step, StepArtifacts, RunFilter,
  CreateSweepInput, SweepRequest, SweepResponse, ExperimentCharts, ExperimentSummary, RunMetric, RunMetrics,
  RunTable, SaveExperimentChartsRequest,
} from './types'
import { ApiError, projectApi, type Paged } from '@/lib/api'

function runListParams(filter?: RunFilter): URLSearchParams {
  const params = new URLSearchParams()
  if (filter?.status) params.set('status', filter.status)
  if (filter?.pipeline) params.set('pipeline_name', filter.pipeline)
  if (filter?.experiment) params.set('experiment', filter.experiment)
  if (filter?.schedule_id) params.set('schedule_id', filter.schedule_id)
  if (filter?.limit) params.set('limit', String(filter.limit))
  if (filter?.offset) params.set('offset', String(filter.offset))
  return params
}

export async function listRuns(projectId: string, filter?: RunFilter): Promise<Run[]> {
  const qs = runListParams(filter).toString()
  return projectApi(projectId).getList<Run>(`/runs${qs ? `?${qs}` : ''}`)
}

/**
 * Like `listRuns`, but for `filter.limit`-paginated views: also returns the
 * total row count matching the filter (ignoring limit/offset), read from the
 * `X-Total-Count` response header the server only sets when a limit was sent.
 */
export async function listRunsPaged(projectId: string, filter: RunFilter): Promise<Paged<Run>> {
  const qs = runListParams(filter).toString()
  return projectApi(projectId).getPaged<Run>(`/runs${qs ? `?${qs}` : ''}`)
}

export async function createSweep(projectId: string, req: CreateSweepInput): Promise<SweepResponse> {
  const { templateId, ...rest } = req
  const body: SweepRequest = rest
  return projectApi(projectId).post<SweepResponse>(`/pipeline-templates/${encodeURIComponent(templateId)}/sweep`, body)
}

export async function listExperimentsPaged(projectId: string, name: string, limit: number, offset: number): Promise<Paged<ExperimentSummary>> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  if (name) params.set('name', name)
  return projectApi(projectId).getPaged<ExperimentSummary>(`/experiments?${params}`)
}

export async function getRun(projectId: string, id: string): Promise<Run> {
  const data = await projectApi(projectId).get<RunDetail>(`/runs/${encodeURIComponent(id)}`)
  return data.run
}

export async function getRunSteps(projectId: string, runID: string): Promise<Step[]> {
  return projectApi(projectId).getList<Step>(`/runs/${encodeURIComponent(runID)}/steps`)
}

export async function patchRun(projectId: string, id: string, req: PatchRunRequest): Promise<Run> {
  return projectApi(projectId).patch<Run>(`/runs/${encodeURIComponent(id)}`, req)
}

export async function cancelRun(projectId: string, id: string): Promise<void> {
  return projectApi(projectId).post(`/runs/${encodeURIComponent(id)}/cancel`)
}

export async function rerunRun(projectId: string, id: string): Promise<RunCreated> {
  return projectApi(projectId).post<RunCreated>(`/runs/${encodeURIComponent(id)}/rerun`)
}

export async function retryRun(projectId: string, id: string): Promise<RunStatus> {
  return projectApi(projectId).post<RunStatus>(`/runs/${encodeURIComponent(id)}/retry`)
}

/** The stream of the step's current attempt, or of the one given. */
export function runLogsStreamURL(projectId: string, runID: string, step: string, attempt?: number): string {
  return `/api/projects/${encodeURIComponent(projectId)}/runs/${encodeURIComponent(runID)}/steps/${encodeURIComponent(step)}/logs/stream${attempt ? `?attempt=${attempt}` : ''}`
}

export async function listArtifacts(projectId: string, runID: string): Promise<StepArtifacts[]> {
  return projectApi(projectId).getList<StepArtifacts>(`/runs/${encodeURIComponent(runID)}/artifacts`)
}

/** `file` is step/artifact/path. */
export function getRunTable(projectId: string, runID: string, file: string) {
  return projectApi(projectId).get<RunTable>(`/runs/${encodeURIComponent(runID)}/tables/${file.split('/').map(encodeURIComponent).join('/')}`)
}

export interface ArtifactDownloadURLParams {
  projectId: string
  runId: string
  step: string
  artifact: string
  filePath: string
}

export function artifactDownloadURL({
  projectId,
  runId,
  step,
  artifact,
  filePath,
}: ArtifactDownloadURLParams): string {
  const path = [artifact, filePath]
    .flatMap(part => part.split('/'))
    .map(encodeURIComponent)
    .join('/')
  return `/api/projects/${encodeURIComponent(projectId)}/runs/${encodeURIComponent(runId)}/artifacts/${encodeURIComponent(step)}/${path}`
}

export async function getLatestRunMetrics(projectId: string, runID: string): Promise<RunMetrics> {
  return projectApi(projectId).get<RunMetrics>(`/runs/${encodeURIComponent(runID)}/metrics/latest`)
}

export interface RunMetricPageOptions {
  cursor?: string
  limit?: number
  step?: string
  keys?: string[]
  since?: string
  until?: string
}

export async function getRunMetricPage(
  projectId: string,
  runID: string,
  options: RunMetricPageOptions = {},
): Promise<{ points: RunMetric[]; nextCursor: string | null }> {
  const params = new URLSearchParams()
  if (options.cursor) params.set('cursor', options.cursor)
  if (options.limit) params.set('limit', String(options.limit))
  if (options.step) params.set('step', options.step)
  for (const key of options.keys ?? []) params.append('key', key)
  if (options.since) params.set('since', options.since)
  if (options.until) params.set('until', options.until)
  const query = params.toString()
  const response = await projectApi(projectId).getCursorList<RunMetric>(
    `/runs/${encodeURIComponent(runID)}/metrics${query ? `?${query}` : ''}`,
  )
  return { points: response.items, nextCursor: response.nextCursor }
}

/** A run's metric records from the first on, and whether there are more than were read. */
export async function getRunMetricHistory(projectId: string, runID: string): Promise<{ points: RunMetric[]; truncated: boolean }> {
  const points: RunMetric[] = []
  let cursor: string | undefined
  for (let page = 0; page < 4; page++) {
    const next = await getRunMetricPage(projectId, runID, { cursor, limit: 5000 })
    points.push(...next.points)
    if (!next.nextCursor) return { points, truncated: false }
    cursor = next.nextCursor
  }
  return { points, truncated: true }
}

/** SSE stream of the project's events, served by the project's owner Member through the Home. */
export function eventsStreamURL(projectId: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/events`
}

const experimentChartsPath = (experiment: string) => `/experiment-charts/${encodeURIComponent(experiment)}`

/** The charts people arranged for an experiment, or null when nobody did. */
export async function getExperimentCharts(projectId: string, experiment: string): Promise<ExperimentCharts | null> {
  try {
    return await projectApi(projectId).get<ExperimentCharts>(experimentChartsPath(experiment))
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return null
    throw error
  }
}

export function saveExperimentCharts(projectId: string, experiment: string, body: SaveExperimentChartsRequest) {
  return projectApi(projectId).put<ExperimentCharts>(experimentChartsPath(experiment), body)
}

export function deleteExperimentCharts(projectId: string, experiment: string) {
  return projectApi(projectId).delete(experimentChartsPath(experiment))
}
