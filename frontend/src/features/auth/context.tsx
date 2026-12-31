/* eslint-disable react-refresh/only-export-components */
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  capabilities as loadCapabilities,
  me,
  logout as apiLogout,
  refresh,
  type AuthCapabilities,
  type AuthUser,
} from './api'
import { configureAuthRefresh } from '@/lib/api'

/** The signed-in identity is a query, so a stale view of access can refetch it. */
export const authKeys = {
  me: () => ['auth', 'me'] as const,
}

interface AuthContextValue {
  user: AuthUser | null
  capabilities: AuthCapabilities | null
  loading: boolean
  /** The server signs users in and nobody is signed in yet. */
  loginRequired: boolean
  /** The user signed out in this tab, as opposed to a session that ended or never was. */
  signedOut: boolean
  /** Whether the server treats the caller as a system admin. */
  isSystemAdmin: boolean
  logout: () => Promise<void>
  setUser: (u: AuthUser | null) => void
}

const AuthContext = createContext<AuthContextValue>({
  user: null,
  capabilities: null,
  loading: true,
  loginRequired: false,
  signedOut: false,
  isSystemAdmin: false,
  logout: async () => {},
  setUser: () => {},
})

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const [capabilities, setCapabilities] = useState<AuthCapabilities | null>(null)
  const [capabilitiesLoading, setCapabilitiesLoading] = useState(true)
  const [signedOut, setSignedOut] = useState(false)
  const userId = useRef<string | null>(null)

  // Every cached query belongs to the identity that fetched it (its project
  // list, its roles, its resources): a different user starts from an empty
  // cache. Cleared before the new user is stored, so nothing reads the old
  // user's data in between.
  const adopt = useCallback((next: AuthUser | null) => {
    const nextId = next?.id ?? null
    if (nextId !== userId.current) {
      userId.current = nextId
      queryClient.removeQueries({ predicate: query => query.queryKey[0] !== authKeys.me()[0] })
      queryClient.getMutationCache().clear()
    }
    return next
  }, [queryClient])

  useEffect(() => {
    loadCapabilities()
      .then((caps) => {
        setCapabilities(caps)
        configureAuthRefresh(caps.login_mode === 'password')
      })
      .catch(() => setCapabilities(null))
      .finally(() => setCapabilitiesLoading(false))
  }, [])

  const signsIn = capabilities?.authentication === true && capabilities.login_routes
  const identity = useQuery({
    queryKey: authKeys.me(),
    queryFn: async () => {
      const current = await me()
      if (current || capabilities?.login_mode !== 'password') return adopt(current)
      return adopt(await refresh())
    },
    enabled: signsIn,
    // Refetched only when invalidated (a 403 means the view of access is
    // stale: features/projects/staleAccess.ts), never on a timer or focus.
    staleTime: Infinity,
    retry: false,
  })
  const user = signsIn ? identity.data ?? null : null

  const setUser = useCallback((next: AuthUser | null) => {
    if (next) setSignedOut(false)
    queryClient.setQueryData(authKeys.me(), adopt(next))
  }, [queryClient, adopt])

  const loading = capabilitiesLoading || (signsIn && identity.isPending)
  const logout = async () => {
    try {
      if (capabilities?.login_routes) {
        await apiLogout()
      }
    } finally {
      setSignedOut(true)
      setUser(null)
    }
  }

  const loginRequired = signsIn && !user
  // The server's rule: with authentication off every caller is a system
  // admin; otherwise the signed-in user's flag decides.
  const isSystemAdmin = capabilities?.authentication === false || user?.system_admin === true

  return (
    <AuthContext.Provider value={{ user, capabilities, loading, loginRequired, signedOut, isSystemAdmin, logout, setUser }}>
      {children}
    </AuthContext.Provider>
  )
}

export function useAuth() {
  return useContext(AuthContext)
}

/** The one system-admin check: users, federation, settings, project create/delete. */
export function useIsSystemAdmin(): boolean {
  return useContext(AuthContext).isSystemAdmin
}

/**
 * Whether the server authenticates callers. False is trusted mode: every
 * route, the MCP endpoint included, is open to whoever reaches the server.
 */
export function useServerAuthenticates(): boolean {
  return useContext(AuthContext).capabilities?.authentication === true
}
