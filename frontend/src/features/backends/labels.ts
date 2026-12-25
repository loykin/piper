import type { CredentialKind } from '@/features/credentials/types'
import type { ArtifactStoreBackend } from './types'

export const ARTIFACT_STORE_LABELS: Record<ArtifactStoreBackend, string> = {
  file: 'File',
  s3: 'S3-compatible',
  http: 'HTTP',
  https: 'HTTPS',
}

// Credential kind each artifact store backend resolves storage.credentialRef
// against. file/http(s) don't use system credentials.
export const BACKEND_CREDENTIAL_KIND: Partial<Record<ArtifactStoreBackend, CredentialKind>> = {
  s3: 's3',
}

// The statistics backends the server names in logs_backend/metrics_backend.
export function statsBackendLabel(kind: string): string {
  switch (kind) {
    case 'sqlite':        return 'SQLite (built-in)'
    case 'postgres':      return 'PostgreSQL (built-in)'
    case 'elasticsearch': return 'Elasticsearch'
    case 'clickhouse':    return 'ClickHouse'
    case 'influxdb':      return 'InfluxDB'
    default:              return kind || '—'
  }
}
