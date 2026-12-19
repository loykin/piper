// notebooks feature types

// NotebookServer mirrors the backend's NotebookServerResponse DTO
// (internal/notebook/model.go), not the internal storage model — `token` (a live
// Jupyter connection secret) and `pid` (internal-only, never rendered) are
// never sent over the wire. See docs/reference/openapi.yaml's NotebookServer schema.
export interface NotebookServer {
  project_id: string
  name: string
  status: 'provisioning' | 'starting' | 'running' | 'stopping' | 'stopped' | 'failed'
  env: string
  /** Read by the server from `yaml`; empty for baremetal. */
  image: string
  /** Why the notebook reached its status (the driver's failure message). */
  reason: string
  endpoint: string
  work_dir: string
  runtime_id?: string
  volume_id: string
  yaml: string
  created_by?: string
  created_at: string
  updated_at: string
}

export interface NotebookHistory {
  id: number
  project_id: string
  name: string
  status: string
  env: string
  endpoint: string
  pid: number
  work_dir: string
  runtime_id?: string
  volume_id: string
  image: string
  reason: string
  yaml: string
  created_by?: string
  deployed_at: string
  stopped_at: string
}

export interface NotebookVolume {
  project_id: string
  id: string
  label: string
  work_dir: string
  status: 'bound' | 'released'
  runtime_id: string
  created_at: string
  updated_at: string
}

/** Body of POST /notebooks; volume_id reuses an existing volume. */
export interface CreateNotebookRequest {
  yaml: string
  volume_id?: string
}
