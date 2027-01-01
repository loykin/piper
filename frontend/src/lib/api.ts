/**
 * Central HTTP client for the Piper API.
 *
 * All project-scoped requests go through `projectApi(projectId)`.
 * System-scoped requests (system settings, users) use `api` directly.
 */

import { parseExactJSON } from '@/lib/exactNumbers'
import type { components } from '@/lib/openapi.gen'

export class ApiError extends Error {
  readonly status: number
  /** The request URL that answered `status` ('' when not from a request). */
  readonly url: string
  constructor(status: number, message: string, url = '') {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.url = url
  }
}

/** The body of every 4xx/5xx answer (OpenAPI schema Error). */
export type ErrorBody = components['schemas']['Error']

export async function parseError(res: Response): Promise<string> {
  const body = await res.text().catch(() => '')
  try {
    const obj = JSON.parse(body) as Partial<ErrorBody>
    return obj.error ?? `${res.status} ${res.statusText}`
  } catch {
    return body || `${res.status} ${res.statusText}`
  }
}

let _refreshPromise: Promise<boolean> | null = null
let _refreshEnabled = false

export function configureAuthRefresh(enabled: boolean) {
  _refreshEnabled = enabled
}

async function tryRefresh(): Promise<boolean> {
  if (_refreshPromise) return _refreshPromise
  _refreshPromise = fetch('/api/auth/refresh', { method: 'POST', credentials: 'include' })
    .then(r => r.ok)
    .catch(() => false)
    .finally(() => { _refreshPromise = null })
  return _refreshPromise
}

async function fetchOk(url: string, init?: RequestInit, retried = false): Promise<Response> {
  const res = await fetch(url, {
    // A form sets its own type, with its boundary.
    headers: init?.body instanceof FormData ? undefined : { 'Content-Type': 'application/json' },
    credentials: 'include',
    ...init,
  })
  if (res.status === 401 && !retried && _refreshEnabled) {
    const ok = await tryRefresh()
    if (ok) return fetchOk(url, init, true)
  }
  if (!res.ok) {
    throw new ApiError(res.status, await parseError(res), url)
  }
  return res
}

async function request<T = unknown>(url: string, init?: RequestInit, parse: (text: string) => unknown = JSON.parse): Promise<T> {
  const res = await fetchOk(url, init)
  const text = await res.text()
  return text ? (parse(text) as T) : (undefined as T)
}

/** One page of a list, and how many rows match. */
export type Paged<T> = { items: T[]; total: number }

/** What every list of the server takes (docs/playbooks/backend/api-conventions.md). */
export interface ListQuery {
  /** At most 200, 50 when left out. */
  limit?: number
  offset?: number
  /** Contained in the columns the list searches. */
  search?: string
  /** A sort name of the list, with `-` in front for descending. */
  sort?: string
}

/** The most rows one request answers. */
export const MAX_ROWS = 200

/** `path` with the parameters of `query` that say something; an array is sent once per value. */
export function withQuery(path: string, query: object = {}): string {
  const params = new URLSearchParams()
  for (const [name, value] of Object.entries(query)) {
    for (const each of Array.isArray(value) ? value : [value]) if (each) params.append(name, String(each))
  }
  return params.size > 0 ? `${path}?${params}` : path
}

/**
 * Thrown when a response doesn't match the list contract — not an array, or
 * a paginated response missing `X-Total-Count`. Surfacing this as an error
 * (instead of coercing it to an empty list) keeps a backend regression from
 * masquerading as "nothing here yet" on a list page.
 */
export class ContractError extends ApiError {
  constructor(url: string, detail: string) {
    super(0, `Unexpected response from ${url}: ${detail}`, url)
    this.name = 'ContractError'
  }
}

async function readJSON(res: Response, parse: (text: string) => unknown = JSON.parse): Promise<unknown> {
  const text = await res.text()
  return text ? parse(text) : undefined
}

async function requestList<T>(url: string): Promise<T[]> {
  return (await requestListWithHeaders<T>(url)).items
}

/** Like `requestList`, but also returns the response headers (for list metadata such as a truncation flag). */
async function requestListWithHeaders<T>(url: string): Promise<{ items: T[]; headers: Headers }> {
  const res = await fetchOk(url)
  const data = await readJSON(res)
  if (!Array.isArray(data)) throw new ContractError(url, 'expected a JSON array')
  return { items: data as T[], headers: res.headers }
}

/** GET one page of a list; the server counts every row that matches in `X-Total-Count`. */
async function requestPaged<T>(url: string, parse?: (text: string) => unknown): Promise<Paged<T>> {
  const res = await fetchOk(url)
  const header = res.headers.get('X-Total-Count')
  const data = await readJSON(res, parse)
  if (!Array.isArray(data)) throw new ContractError(url, 'expected a JSON array')
  const total = header === null ? NaN : Number(header)
  if (!Number.isFinite(total)) throw new ContractError(url, 'missing X-Total-Count header')
  return { items: data as T[], total }
}

/** GET a cursor-paginated list; the next cursor comes from `X-Next-Cursor`. */
async function requestCursorList<T>(url: string): Promise<{ items: T[]; nextCursor: string | null }> {
  const res = await fetchOk(url)
  const data = await readJSON(res)
  if (!Array.isArray(data)) throw new ContractError(url, 'expected a JSON array')
  return { items: data as T[], nextCursor: res.headers.get('X-Next-Cursor') }
}

/** A path as a URL: each segment escaped, the slashes kept. */
export function encodePath(path: string): string {
  return path.split('/').map(encodeURIComponent).join('/')
}

// ── system-scoped endpoints (no project prefix) ──────────────────────────────

export const api = {
  get: <T>(path: string) => request<T>(path),
  getList: <T>(path: string) => requestList<T>(path),
  getPaged: <T>(path: string, query?: object) => requestPaged<T>(withQuery(path, query)),
  getCursorList: <T>(path: string) => requestCursorList<T>(path),
  post: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'POST', body: body !== undefined ? JSON.stringify(body) : undefined }),
  put: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'PUT', body: body !== undefined ? JSON.stringify(body) : undefined }),
  patch: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'PATCH', body: body !== undefined ? JSON.stringify(body) : undefined }),
  delete: (path: string) => request<void>(path, { method: 'DELETE' }),
  getText: async (path: string) => (await fetchOk(path)).text(),
  getBlob: async (path: string) => (await fetchOk(path)).blob(),
}

// ── project-scoped endpoints ──────────────────────────────────────────────────

export function projectApi(projectId: string) {
  const base = `/api/projects/${encodeURIComponent(projectId)}`
  return {
    get: <T>(path: string) => request<T>(`${base}${path}`),
    /** For answers with parameters. Others stay with numbers: a large metric is no bigint. */
    getExact: <T>(path: string) => request<T>(`${base}${path}`, undefined, parseExactJSON),
    getPagedExact: <T>(path: string, query?: object) => requestPaged<T>(withQuery(`${base}${path}`, query), parseExactJSON),
    getList: <T>(path: string) => requestList<T>(`${base}${path}`),
    getListWithHeaders: <T>(path: string) => requestListWithHeaders<T>(`${base}${path}`),
    getPaged: <T>(path: string, query?: object) => requestPaged<T>(withQuery(`${base}${path}`, query)),
    getCursorList: <T>(path: string) => requestCursorList<T>(`${base}${path}`),
    post: <T>(path: string, body?: unknown) =>
      request<T>(`${base}${path}`, {
        method: 'POST',
        body: body !== undefined ? JSON.stringify(body) : undefined,
      }),
    put: <T>(path: string, body?: unknown) =>
      request<T>(`${base}${path}`, {
        method: 'PUT',
        body: body !== undefined ? JSON.stringify(body) : undefined,
      }),
    patch: <T>(path: string, body?: unknown) =>
      request<T>(`${base}${path}`, {
        method: 'PATCH',
        body: body !== undefined ? JSON.stringify(body) : undefined,
      }),
    delete: (path: string) => request<void>(`${base}${path}`, { method: 'DELETE' }),
    upload: <T>(path: string, form: FormData) => request<T>(`${base}${path}`, { method: 'POST', body: form }),
    /** Browser proxy URL (not /api prefix) */
    /** PUT a file's bytes as they are. */
    putFile: (path: string, file: File) =>
      request<void>(`${base}${path}`, { method: 'PUT', body: file, headers: { 'Content-Type': 'application/octet-stream' } }),
    proxyBase: `/projects/${encodeURIComponent(projectId)}`,
  }
}
