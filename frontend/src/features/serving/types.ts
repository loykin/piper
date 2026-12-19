// serving feature types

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

export interface ServiceHistory {
  id: number
  project_id: string
  name: string
  run_id: string
  artifact: string
  status: string
  reason: string
  endpoint: string
  namespace?: string
  pid: number
  yaml: string
  created_by?: string
  deployed_at: string
  stopped_at: string
}

/** Body of POST /services. */
export interface CreateServiceRequest {
  yaml: string
}
