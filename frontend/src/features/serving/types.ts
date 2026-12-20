// serving feature types
import type { HistoryEntry } from '@/shared/history'

export interface Service {
  project_id: string
  name: string
  run_id: string
  artifact: string
  status: 'starting' | 'running' | 'stopped' | 'failed'
  /** Why the service reached its current status; empty while healthy. */
  reason: string
  endpoint: string
  namespace?: string
  pid: number
  runtime_id?: string
  yaml: string
  created_by?: string
  created_at: string
  updated_at: string
}

/** One ended deployment: the common history fields plus the service's own. */
export interface ServiceHistory extends HistoryEntry {
  run_id: string
  artifact: string
  /** Where the deployment served while it ran. */
  endpoint: string
  namespace?: string
}

/** Body of POST /services. */
export interface CreateServiceRequest {
  yaml: string
}
