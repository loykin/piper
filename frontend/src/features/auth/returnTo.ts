const BASE = '/ui'

function isPage(pathname: string) {
  return pathname.startsWith(`${BASE}/`) && pathname !== `${BASE}/` && !/^\/ui\/login\/?$/.test(pathname)
}

/** The login route for a caller who asked for `page`; it carries the whole address. */
export function loginPath(page: Pick<Location, 'pathname' | 'search' | 'hash'>): string {
  if (!isPage(page.pathname)) return '/login'
  return `/login?${new URLSearchParams({ next: page.pathname + page.search + page.hash })}`
}

/**
 * The address to open after sign-in, or undefined for the landing page.
 * `next` comes from a link anybody can write: only a page of this app counts.
 */
export function returnPath(search: string, origin: string): string | undefined {
  const next = new URLSearchParams(search).get('next')
  if (!next || !URL.canParse(next, origin)) return undefined
  const url = new URL(next, origin)
  return url.origin === origin && isPage(url.pathname) ? url.pathname + url.search + url.hash : undefined
}
