import type { ListQuery } from '@/lib/api'

// runs feature types

export interface StepInput {
  defaults: Record<string, unknown>
  effective: Record<string, unknown>
}

/** What a pipeline declares of a metric in spec.metrics. */
export interface MetricDefinition {
  /** The metric in every step, or `step/name` for one step. */
  name: string
  label?: string
  description?: string
  unit?: string
  goal?: 'lowest' | 'highest'
}

export interface Run {
  metric_definitions?: MetricDefinition[]
  step_inputs?: Record<string, StepInput>
  id: string
  project_id: string
  /** What a person calls the run; it need not be unique. */
  name?: string
  schedule_id?: string
  schedule_name?: string
  experiment?: string
  pipeline_name: string
  pipeline_version?: number
  status: 'running' | 'success' | 'failed' | 'canceled'
  started_at: string
  ended_at?: string
  scheduled_at?: string
  /** Only the run itself has it, not a row of a list. */
  pipeline_yaml?: string
  params_json?: string
  created_by?: string
  // The template version the run started from; absent for a raw-YAML run.
  template_version_id?: string
  /** Someone marked it Keep: retention deletes neither the run nor its files. */
  keep: boolean
  /** How far its deletion is; absent for a whole run. */
  deletion?: 'files' | 'files_done' | 'run'
  files_deleted_at?: string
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

/** The run a POST started: create, rerun, retry, template run. */
export interface RunCreated {
  run_id: string
}

/** Body of PATCH /runs/{id}. An empty name removes it. */
export interface PatchRunRequest {
  name?: string
  keep?: boolean
}

/** Body of POST /runs/{id}/cancel: the run's status after the request. */
export interface RunStatus {
  status: Run['status']
}

/** What becomes of a run as things are now; empty when no period holds for it. */
export interface RunRetention {
  files_at?: string
  run_at?: string
  held_by?: 'keep' | 'in_use' | 'newest'
}

export interface RunDetail {
  run: Run
  steps: Step[]
  retention: RunRetention
}

export interface ArtifactFile {
  path: string
  size: number
  modified_at: string
}

export interface ArtifactEntry {
  name: string
  files: ArtifactFile[]
}

export interface StepArtifacts {
  step: string
  artifacts: ArtifactEntry[]
}

/** A CSV or TSV file a run kept. */
export interface RunTable {
  path: string
  columns: RunTableColumn[]
  /** A number in a number column, else the text as written; null for an empty cell. */
  rows: (string | number | null)[][]
}

export interface RunTableColumn {
  name: string
  type: 'number' | 'time' | 'text'
}

export interface RunQuery extends ListQuery {
  status?: Run['status']
  pipeline_name?: string
  experiment?: string
  schedule_id?: string
}

/** A pipeline that has runs. */
export interface PipelineSummary {
  name: string
  latest: string
}

export interface SweepTrial {
  name?: string
  params: Record<string, unknown>
}

/** Body of POST /pipeline-templates/{id}/sweep. */
export interface SweepRequest {
  experiment: string
  runs: SweepTrial[]
}

// A sweep always starts from a saved template version: the server rewrites
// the template's local sources to its snapshot, as it does for a single Run.
export interface CreateSweepInput extends SweepRequest {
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

/** One chart of an experiment and its place on a grid of 12 columns. */
export interface ExperimentChart {
  id: string
  type: 'bars' | 'curve' | 'scatter' | 'stacked' | 'grouped' | 'pie' | 'line' | 'histogram' | 'table' | 'output'
  title?: string
  /** The file drawn of every run, as step/artifact/path; without it the chart draws metrics. */
  file?: string
  /** Each `metric:step/key`, or `column:name` of the file. */
  y: string[]
  /** Of a scatter `metric:step/key` or `param:step/key`, of a curve `record` or `time`, of a file `column:name`. */
  x?: string
  /** The `column:name` whose values are drawn apart. */
  series?: string
  /** Of bars. */
  goal?: 'lowest' | 'highest'
  /** #rrggbb of what has a name in a stacked, grouped, pie or line, where it was chosen. */
  colors?: Record<string, string>
  layout: ExperimentChartLayout
}

export interface ExperimentChartLayout { x: number; y: number; w: number; h: number }

/** What people put on the page of an experiment. */
export interface ExperimentCharts {
  description?: string
  /** None while nobody arranged them: the page shows its default ones. */
  charts?: ExperimentChart[]
  revision: string
  updated_by?: string
  updated_at: string
}

/** The whole page: what is left out is taken away. */
export interface SaveExperimentChartsRequest {
  description?: string
  charts?: ExperimentChart[]
  /** The revision the page was made from; none when nothing was stored. */
  revision?: string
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
