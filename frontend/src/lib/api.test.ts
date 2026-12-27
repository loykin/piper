import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, configureAuthRefresh, ContractError, projectApi } from './api'

function mockResponse(body: unknown, headers: Record<string, string> = {}) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status: 200, headers })))
}

afterEach(() => vi.unstubAllGlobals())

describe('list contract', () => {
  it('getPaged returns items and total', async () => {
    mockResponse([{ id: 'a' }], { 'X-Total-Count': '7' })
    await expect(api.getPaged('/x')).resolves.toEqual({ items: [{ id: 'a' }], total: 7 })
  })

  it('getPaged rejects a missing X-Total-Count', async () => {
    mockResponse([])
    await expect(api.getPaged('/x')).rejects.toBeInstanceOf(ContractError)
  })

  it('getList rejects a null body instead of showing an empty list', async () => {
    mockResponse(null)
    await expect(api.getList('/x')).rejects.toBeInstanceOf(ContractError)
  })
})

describe('an expired session', () => {
  // Every kind of request renews it: a preview and an upload once did not.
  const calls: Record<string, () => Promise<unknown>> = {
    get: () => api.get('/x'),
    getText: () => api.getText('/x'),
    upload: () => projectApi('p').upload('/x', new FormData()),
  }
  for (const [name, call] of Object.entries(calls)) {
    it(`is renewed once and the request repeated: ${name}`, async () => {
      let renewed = false
      vi.stubGlobal('fetch', vi.fn(async (url: string) => {
        if (url === '/api/auth/refresh') renewed = true
        return new Response('{}', { status: renewed ? 200 : 401 })
      }))
      configureAuthRefresh(true)
      await call()
      configureAuthRefresh(false)
      expect(renewed).toBe(true)
    })
  }

  it('leaves the content type of a form to the browser', async () => {
    mockResponse({})
    await projectApi('p').upload('/x', new FormData())
    expect(vi.mocked(fetch).mock.calls[0][1]?.headers).toBeUndefined()
  })
})
