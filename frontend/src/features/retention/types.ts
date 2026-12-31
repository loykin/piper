/** Days after the end of a run: null follows the installation, 0 is never. */
export interface PutRetentionRequest {
  files_days: number | null
  run_days: number | null
}

export interface RetentionPass {
  at: string
  files: number
  runs: number
  failed: boolean
}

export interface Retention extends PutRetentionRequest {
  updated_by?: string
  updated_at?: string
  /** Seconds, 0 for never. */
  installation: { files_seconds: number; run_seconds: number }
  last_deleted?: RetentionPass
}

export interface RetentionPreview {
  files: number
  runs: number
  oldest?: string
  kept: { keep: number; in_use: number; newest: number }
}
