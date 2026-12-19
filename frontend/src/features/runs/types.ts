// runs feature types

export interface Run {
  id: string
  project_id: string
  schedule_id?: string
  experiment?: string
  pipeline_name: string
  pipeline_version?: number
  status: 'scheduled' | 'running' | 'success' | 'failed' | 'canceled'
  started_at: string
  ended_at?: string
  scheduled_at?: string
  pipeline_yaml: string
  params_json?: string
  created_by?: string
  // The template version the run started from; absent for a raw-YAML run.
  template_version_id?: string
}

/** A run of GET /runs: its steps are included only with include_steps=true. */
export interface RunWithSteps extends Run {
  steps?: Step[]
}

export interface Step {
  project_id: string
  run_id: string
  step_name: string
  status: 'pending' | 'running' | 'done' | 'failed' | 'skipped' | 'canceled'
  started_at?: string
  ended_at?: string
  attempts: number
  error?: string
}

/** Body of POST /runs. */
export interface SubmitRunRequest {
  yaml: string
  params?: Record<string, unknown>
  experiment?: string
  vars?: {
    scheduled_at?: string
    run_started_at?: string
    data_interval_end?: string
  }
}

/** The run a POST started (create, rerun, retry). */
export interface RunCreated {
  run_id: string
}

/** Body of POST /runs/{id}/cancel: the run's status after the request. */
export interface RunStatus {
  status: Run['status']
}

export interface RunDetail {
  run: Run
  steps: Step[]
}

export interface LogLine {
  id: number
  event_id?: string
  project_id: string
  run_id: string
  step_name: string
  ts: string
  stream: 'stdout' | 'stderr'
  line: string
}

export interface StatsCapabilities {
  full_text_search: boolean
  time_range: boolean
  metric_key_filter: boolean
  healthy: boolean
  degraded: boolean
  pending_bytes: number
  last_error?: string
  logs_backend: string
  metrics_backend: string
}

export interface CreateRunOptions {
  params?: Record<string, unknown>
  vars?: {
    scheduled_at?: string
  }
}

export interface ArtifactFile {
  path: string
  size: number
  modified_at: string
}

export interface ArtifactEntry {
  name: string
  type?: string  // viewer hint: tensorboard, html, table, image
  files: ArtifactFile[]
}

export interface StepArtifacts {
  step: string
  artifacts: ArtifactEntry[]
}

export interface RunFilter {
  status?: string
  pipeline?: string
  experiment?: string
  metric_step?: string
  metric_key?: string
  metric_order?: string
  schedule_id?: string
  include_steps?: boolean
  /** Caps the number of rows returned. Omit for "no limit" (existing behavior). */
  limit?: number
  offset?: number
}

export interface SweepTrial {
  params: Record<string, unknown>
}

/** Body of POST /pipeline-templates/{id}/sweep. */
export interface SweepPipelineTemplateRequest {
  experiment: string
  runs: SweepTrial[]
}

// A sweep always starts from a saved template version: the server rewrites
// the template's local sources to its snapshot, as it does for a single Run.
export interface SweepRequest extends SweepPipelineTemplateRequest {
  templateId: string
}

export interface SweepResponse {
  experiment: string
  run_ids: string[]
}

export interface ExperimentSummary {
  name: string
  runs: number
  success: number
  failed: number
  running: number
  latest: string
}

export interface RunMetric {
  id: number
  event_id?: string
  project_id: string
  run_id: string
  step_name: string
  key: string
  value: number
  ts: string
}

export type RunMetrics = RunMetric[]
export type RunMetricValues = Record<string, Record<string, number>>
