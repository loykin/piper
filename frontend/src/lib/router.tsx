/* eslint-disable react-refresh/only-export-components */
import { useCallback } from 'react'
import { Link, useNavigate as useTanStackNavigate, useParams as useTanStackParams, useRouter, useRouterState } from '@tanstack/react-router'

type NavigateOptions = {
  replace?: boolean
}

type SearchParamsInit = string | URLSearchParams | Record<string, string>

function splitTo(to: string) {
  const [pathname, search = ''] = to.split('?', 2)
  return {
    to: pathname || '/',
    search: search ? Object.fromEntries(new URLSearchParams(search)) : undefined,
  }
}

export function useNavigate() {
  const navigate = useTanStackNavigate()
  return useCallback((to: string | number, options?: NavigateOptions) => {
    if (typeof to === 'number') {
      window.history.go(to)
      return
    }
    const next = splitTo(to)
    return navigate({
      to: next.to,
      search: next.search,
      replace: options?.replace,
    })
  }, [navigate])
}

/** Opens a whole address of this app (`/ui/…`, search and hash) exactly as it is written. */
export function useReplaceAddress() {
  const { history } = useRouter()
  return useCallback((address: string) => history.replace(address), [history])
}

export function useParams<T extends Record<string, string | undefined> = Record<string, string | undefined>>() {
  return useTanStackParams({ strict: false } as never) as T
}

// A path param of the rendered route match, or undefined when that route has
// no such param. Read from the router's matches, not by splitting the
// pathname: a static route such as `/projects/new` never yields a
// `project_id`, and while a navigation is still loading its route module the
// value stays the one of the route on screen.
export function useRouteParam(name: string): string | undefined {
  return useRouterState({
    select: state => (state.matches.at(-1)?.params as Record<string, string | undefined> | undefined)?.[name],
  })
}

export function useLocation() {
  return useRouterState({ select: state => state.location })
}

export function useSearchParams(): [
  URLSearchParams,
  (next: SearchParamsInit, options?: NavigateOptions) => void,
] {
  const location = useLocation()
  const navigate = useTanStackNavigate()
  const params = new URLSearchParams(location.searchStr)

  function setSearchParams(next: SearchParamsInit, options?: NavigateOptions) {
    const searchParams = typeof next === 'string'
      ? new URLSearchParams(next)
      : next instanceof URLSearchParams
        ? next
        : new URLSearchParams(next)
    void navigate({
      to: location.pathname,
      search: Object.fromEntries(searchParams),
      replace: options?.replace,
    })
  }

  return [params, setSearchParams]
}

export { Link }

export { CatchBoundary } from '@tanstack/react-router'
