// tensorboard feature types

export interface TensorBoard {
  project_id: string
  name: string
  /** The run whose logs it shows. */
  run_id: string
  artifact: string
  status: 'starting' | 'running' | 'stopped' | 'failed'
  /** Why it reached its current status; empty while healthy. */
  reason: string
  endpoint: string
  namespace?: string
  yaml: string
  created_by?: string
  created_at: string
  updated_at: string
}

/** Body of POST /tensorboards. */
export interface CreateTensorBoardRequest {
  yaml: string
}
