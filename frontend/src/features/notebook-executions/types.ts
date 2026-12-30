export type NotebookExecutionStatus =
  | 'awaiting_approval' | 'queued' | 'running' | 'cancelling'
  | 'succeeded' | 'failed' | 'timed_out' | 'cancelled' | 'conflicted'

export type NotebookExecutionErrorCode =
  | 'notebook_not_running' | 'kernel_unavailable' | 'kernel_died'
  | 'execution_timeout' | 'execution_cancelled' | 'content_conflict'
  | 'path_invalid' | 'output_too_large' | 'approval_required'
  | 'approval_denied' | 'runtime_unavailable' | 'recovery_uncertain'

export interface NotebookExecution {
  id: string
  project_id: string
  notebook_name: string
  notebook_path: string
  result_path?: string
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
  approved_by?: string
  approved_at?: string
  denied_by?: string
  denied_at?: string
  queued_at: string
  started_at?: string
  finished_at?: string
  updated_at: string
}

/** A cell output of the notebook format (nbformat v4); output_type says which fields it has. */
export interface NotebookOutput {
  output_type: string
  name?: string
  text?: string[]
  /** Content by MIME type: a string or an array of strings, or JSON for a JSON type. */
  data?: Record<string, unknown>
  metadata?: Record<string, unknown>
  execution_count?: number
  ename?: string
  evalue?: string
  traceback?: string[]
}

export interface NotebookExecutionCell {
  /** Position in the notebook, counting every cell from 0. */
  index: number
  id: string
  source: string
  /** What the cell produced, only once the execution ended. */
  outputs?: NotebookOutput[]
}

/** The cells an execution runs or ran, read from the notebook server. */
export interface NotebookExecutionCells {
  /** How a cell execution changes the notebook; absent when the whole notebook runs. */
  edit_mode?: 'append' | 'replace'
  cells: NotebookExecutionCell[]
}

export type ExecutionPolicy = 'disabled' | 'approval_required' | 'allowed'

/** The answer of GET /notebook-execution-policy: what agents may do over MCP. */
export interface ExecutionPolicySetting {
  mcp_policy: ExecutionPolicy
  /** Agents may read the contents of run artifacts. */
  artifact_contents: boolean
}

/** Body of PUT /notebook-execution-policy: what it leaves out stays. */
export type ExecutionPolicyChange = Partial<ExecutionPolicySetting>
