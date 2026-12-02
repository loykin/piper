import { afterEach, describe, expect, it, vi } from 'vitest'
import { login } from './api'

afterEach(() => vi.unstubAllGlobals())

describe('auth error messages', () => {
  it('shows the server error text, not the raw JSON body', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'invalid credentials' }), { status: 401 })))
    await expect(login({ username: 'admin', password: 'wrong' })).rejects.toThrow(/^invalid credentials$/)
  })

  it('falls back to the plain body when it is not JSON', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('gateway down', { status: 502 })))
    await expect(login({ username: 'admin', password: 'x' })).rejects.toThrow(/^gateway down$/)
  })
})
