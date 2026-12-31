// pipelines feature types

export interface PipelineTemplate {
  id: string
  project_id: string
  name: string
  version: number
  description: string
  tags: string[]
  yaml: string
  volume_id: string
  created_by?: string
  /** The name an MCP client gave when an agent saved the version; absent when a person did. */
  client_id?: string
  created_at: string
  updated_at: string
}

export interface CreatePipelineRequest {
  yaml: string
  volume_id?: string
}

export interface TriggerRunRequest {
  name?: string
  params?: Record<string, unknown>
}


