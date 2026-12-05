import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, ContractError } from '@/lib/api'
import { listVolumeFiles } from './api'

function mockResponse(status: number, body: unknown, headers: Record<string, string> = {}) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status, headers })))
}

afterEach(() => vi.unstubAllGlobals())

describe('listVolumeFiles', () => {
  it('returns the files and the truncation flag', async () => {
    mockResponse(200, ['a.ipynb'], { 'X-Piper-Files-Truncated': 'true' })
    await expect(listVolumeFiles('p', 'v')).resolves.toEqual({ files: ['a.ipynb'], truncated: true, state: 'ready' })
  })

  it('maps 503 to transitioning and 409 to unavailable', async () => {
    mockResponse(503, { error: 'starting' })
    await expect(listVolumeFiles('p', 'v')).resolves.toMatchObject({ state: 'transitioning' })
    mockResponse(409, { error: 'gone' })
    await expect(listVolumeFiles('p', 'v')).resolves.toMatchObject({ state: 'unavailable' })
  })

  it('throws on other failures and on a non-array body', async () => {
    mockResponse(500, { error: 'boom' })
    await expect(listVolumeFiles('p', 'v')).rejects.toBeInstanceOf(ApiError)
    mockResponse(200, null)
    await expect(listVolumeFiles('p', 'v')).rejects.toBeInstanceOf(ContractError)
  })
})
