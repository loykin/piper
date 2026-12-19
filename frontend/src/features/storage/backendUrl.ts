// storage feature — reads a (redacted) storage URL into its display fields.
//
// storage.url stays a single opaque string on the wire (see
// StorageSettingsView), but "s3://bucket?endpoint=...&s3ForcePathStyle=true"
// is not something a page should show raw. parseStorageURL splits it into a
// backend type and that backend's identifying, non-secret fields.

export type StorageBackendType = 'file' | 's3' | 'http'

export interface StorageLocation {
  backend: StorageBackendType
  path: string // file only — the store's directory
  bucket: string // s3 only
  endpoint: string // s3 only — e.g. http://localhost:9000
  region: string // s3 only
  forcePathStyle: boolean // s3 only
}

function emptyLocation(): StorageLocation {
  return { backend: 'file', path: '', bucket: '', endpoint: '', region: '', forcePathStyle: true }
}

export function parseStorageURL(url: string): StorageLocation {
  const empty = emptyLocation()
  const trimmed = url.trim()
  if (!trimmed) return empty
  let u: URL
  try {
    u = new URL(trimmed)
  } catch {
    return empty
  }
  switch (u.protocol) {
    case 'file:':
      // Same reading as the server's storage.Open: file:///abs/path is
      // /abs/path, file://./rel is ./rel.
      return { ...empty, path: decodeURIComponent(u.host && u.host !== 'localhost' ? u.host + u.pathname : u.pathname) }
    case 's3:':
      return {
        ...empty,
        backend: 's3',
        bucket: u.hostname,
        endpoint: u.searchParams.get('endpoint') ?? '',
        region: u.searchParams.get('region') ?? '',
        forcePathStyle: u.searchParams.get('s3ForcePathStyle') !== 'false',
      }
    case 'http:':
    case 'https:':
      return { ...empty, backend: 'http' }
    default:
      return empty
  }
}

export const BACKEND_LABELS: Record<StorageBackendType, string> = {
  file: 'File',
  s3: 'S3-compatible',
  http: 'HTTP(S)',
}

// Credential kind each backend resolves storage.credentialRef against.
// file/http don't use system credentials for storage access.
export const BACKEND_CREDENTIAL_KIND: Partial<Record<StorageBackendType, 's3'>> = {
  s3: 's3',
}
