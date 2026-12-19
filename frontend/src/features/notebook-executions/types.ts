export type NotebookExecutionStatus =
  | 'awaiting_approval' | 'queued' | 'running' | 'cancelling'
  | 'succeeded' | 'failed' | 'timed_out' | 'cancelled' | 'conflicted'

export type NotebookExecutionErrorCode =
  | 'notebook_not_running' | 'kernel_unavailable' | 'kernel_died'
  | 'execution_timeout' | 'execution_cancelled' | 'content_conflict'
  | 'path_invalid' | 'output_too_large' | 'approval_required'
  | 'approval_denied' | 'runtime_unavailable' | 'recovery_uncertain'

// One cell's entry in an execution's output summary.
export interface NotebookCellOutputStatus {
  cell_index: number
  cell_id?: string
  status: 'ok' | 'error' | 'skipped'
  execution_count?: number
  preview?: string
  error_name?: string
  error_value?: string
  truncated?: boolean
}

// The capped status summary of an execution, not the notebook's output.
export interface NotebookOutputSummary {
  cells: NotebookCellOutputStatus[]
  truncated?: boolean
}

export interface NotebookExecution {
  id: string
  project_id: string
  notebook_name: string
  notebook_path: string
  result_path?: string
  kernel_session_id?: string
  kind: 'notebook' | 'cell'
  status: NotebookExecutionStatus
  // User ids. The UI resolves names from the project's members (control
  // plane); the execution plane that serves this resource has no users.
  requested_by?: string
  client_id?: string
  source_sha256?: string
  base_content_hash?: string
  current_cell: number
  total_cells: number
  error_code?: NotebookExecutionErrorCode
  error_message?: string
  output_summary?: NotebookOutputSummary
  approved_by?: string
  approved_at?: string
  denied_by?: string
  denied_at?: string
  queued_at: string
  started_at?: string
  finished_at?: string
  updated_at: string
}

export type ExecutionPolicy = 'disabled' | 'approval_required' | 'allowed'

/** Body of GET and PUT /notebook-execution-policy. */
export interface ExecutionPolicySetting {
  mcp_policy: ExecutionPolicy
}
