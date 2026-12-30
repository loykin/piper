export type { AuthUser, AuthCapabilities, BootstrapStatus, ChangePasswordRequest, LoginRequest, SessionUser } from './types'
import type { AuthUser, AuthCapabilities, BootstrapStatus, ChangePasswordRequest, LoginRequest, SessionUser } from './types'
import { api, parseError } from '@/lib/api'

async function handleResponse<T>(res: Response): Promise<T> {
  if (!res.ok) {
    throw new Error(await parseError(res))
  }
  const text = await res.text()
  return text ? (JSON.parse(text) as T) : (undefined as T)
}

export async function capabilities(): Promise<AuthCapabilities> {
  const res = await fetch('/api/capabilities', { credentials: 'include' })
  return handleResponse<AuthCapabilities>(res)
}

export async function bootstrapStatus(): Promise<BootstrapStatus> {
  const res = await fetch('/api/auth/bootstrap-status', { credentials: 'include' })
  return handleResponse<BootstrapStatus>(res)
}

export async function bootstrap(req: LoginRequest): Promise<AuthUser> {
  const res = await fetch('/api/auth/bootstrap', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    credentials: 'include',
  })
  return handleResponse<AuthUser>(res)
}

export async function login(req: LoginRequest): Promise<AuthUser> {
  const res = await fetch('/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    credentials: 'include',
  })
  const data = await handleResponse<SessionUser>(res)
  return data.user
}

/** Asks for an account; it cannot sign in until a system admin approves it. */
export async function signUp(req: LoginRequest): Promise<void> {
  const res = await fetch('/api/auth/signup', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    credentials: 'include',
  })
  await handleResponse<unknown>(res)
}

/** Changes the caller's password; the server ends their other sessions. */
export async function changePassword(req: ChangePasswordRequest): Promise<AuthUser> {
  const data = await api.post<SessionUser>('/api/auth/password', req)
  return data.user
}

export async function logout(): Promise<void> {
  const res = await fetch('/api/auth/logout', { method: 'POST', credentials: 'include' })
  await handleResponse<void>(res)
}

export async function refresh(): Promise<AuthUser | null> {
  const res = await fetch('/api/auth/refresh', {
    method: 'POST',
    credentials: 'include',
  })
  if (!res.ok) return null
  const data = await res.json() as SessionUser
  return data.user
}

/** The signed-in user; null when nobody is (401). Any other failure throws. */
export async function me(): Promise<AuthUser | null> {
  const res = await fetch('/api/auth/me', { credentials: 'include' })
  if (res.status === 401) return null
  return handleResponse<AuthUser>(res)
}
