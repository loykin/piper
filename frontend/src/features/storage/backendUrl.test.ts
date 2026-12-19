import { describe, expect, it } from 'vitest'
import { parseStorageURL } from './backendUrl'

describe('parseStorageURL', () => {
  it('reads a file store path the way the server opens it', () => {
    expect(parseStorageURL('file:///var/lib/piper/store')).toMatchObject({ backend: 'file', path: '/var/lib/piper/store' })
    expect(parseStorageURL('file://./piper-outputs/store')).toMatchObject({ backend: 'file', path: './piper-outputs/store' })
    expect(parseStorageURL('file:///tmp/a%20b')).toMatchObject({ backend: 'file', path: '/tmp/a b' })
  })

  it('reads the s3 bucket, endpoint and region from a redacted URL', () => {
    expect(parseStorageURL('s3://artifacts?accessKey=***&endpoint=http%3A%2F%2Fminio%3A9000&region=eu-west-1&s3ForcePathStyle=false&secretKey=***'))
      .toMatchObject({ backend: 's3', bucket: 'artifacts', endpoint: 'http://minio:9000', region: 'eu-west-1', forcePathStyle: false })
  })

  it('treats http and https as the HTTP backend', () => {
    expect(parseStorageURL('https://store.example/piper').backend).toBe('http')
  })

  it('falls back to file with no path for an empty or unparseable URL', () => {
    expect(parseStorageURL('')).toMatchObject({ backend: 'file', path: '' })
    expect(parseStorageURL('not a url')).toMatchObject({ backend: 'file', path: '' })
  })
})
