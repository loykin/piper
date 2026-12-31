// schedules feature types
import type { Run } from '@/features/runs/types'
export type { Run }

export interface Schedule {
  id: string
  project_id: string
  name: string
  /** Only the schedule itself has it, not a row of the list. */
  pipeline_yaml?: string
  template_version_id?: string
  template_name?: string
  template_version?: number
  schedule_type: 'immediate' | 'once' | 'cron'
  cron_expr?: string
  enabled: boolean
  max_runs: number
  params_json?: string
  last_run_at?: string
  next_run_at: string
  created_at: string
  updated_at: string
}

export interface CreateScheduleOptions {
  name: string
  yaml: string
  type: 'immediate' | 'once' | 'cron'
  cron?: string
  run_at?: string
  max_runs?: number
  params?: Record<string, unknown>
}

/** Body of POST /schedules: the created schedule's id. */
export interface ScheduleCreated {
  schedule_id: string
}

/** Body of PATCH /schedules/{id}; an absent field is left unchanged. */
export interface PatchScheduleRequest {
  enabled?: boolean
  max_runs?: number
}

/** Body of GET /schedules/next-runs: when a cron expression fires next, soonest first. */
export interface NextRuns {
  next_runs: string[]
}

/** Body of POST /schedules/{id}/backfill. */
export interface BackfillRequest {
  from: string
  to: string
}

/** Body of a backfill's response: the runs it created. */
export interface BackfillResponse {
  run_ids: string[]
}

/** Body of POST /pipeline-templates/:id/deploy — a cron schedule bound to one template version. */
export interface DeployTemplateRequest {
  cron: string
  enabled?: boolean
  max_runs?: number
  params?: Record<string, unknown>
}
