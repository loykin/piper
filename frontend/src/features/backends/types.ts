// backends feature types — one Member's artifact store and statistics
// backends (GET /api/system/federation/members/{member_id}/backends).

export type BackendState = 'healthy' | 'degraded' | 'unreachable'

// The current state of one backend; message is redacted by the server.
export interface BackendHealth {
  state: BackendState
  message: string
}

export type ArtifactStoreBackend = 'file' | 's3' | 'http' | 'https'

export interface ArtifactStoreStatus {
  backend: ArtifactStoreBackend
  // The running store's URL, redacted; file://<output_dir>/store when built in.
  url: string
  // storage.url is unset.
  built_in: boolean
  credential_ref: string
  token_set: boolean
  health: BackendHealth
}

// The statistics backends' capabilities and health. Also the body of the
// project route GET /stats/capabilities (the Log Viewer's degraded notice).
export interface StatsStatus {
  logs_backend: string
  metrics_backend: string
  full_text_search: boolean
  time_range: boolean
  metric_key_filter: boolean
  pending_bytes: number
  health: BackendHealth
}

export interface MemberBackends {
  artifact_store: ArtifactStoreStatus
  stats: StatsStatus
}
