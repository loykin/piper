import type { SweepTrial } from '@/features/runs/types'

export type RunRequestStatus = 'awaiting_approval' | 'starting' | 'started' | 'failed' | 'denied' | 'cancelled'

/** Runs of a saved template version that an MCP client asked for. */
export interface AgentRunRequest {
  id: string
  project_id: string
  template_version_id: string
  template_name: string
  template_version: number
  experiment?: string
  runs: SweepTrial[]
  status: RunRequestStatus
  error?: string
  /** In the order of `runs`; empty until started. */
  run_ids: string[]
  requested_by?: string
  /** The name the MCP client gave; not proof of who it is. */
  client_id?: string
  decided_by?: string
  decided_at?: string
  created_at: string
  updated_at: string
}
