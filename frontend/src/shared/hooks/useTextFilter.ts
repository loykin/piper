import { useMemo } from 'react'

/**
 * Case-insensitive substring filter for a list that is whole on the page. A
 * list of the server is searched there (docs/playbooks/frontend/resource-pages.md
 * rule 11). `items` should be the query's own array, not a `?? []` fallback, so
 * the memo only recomputes when the data changes.
 */
export function useTextFilter<T>(items: T[] | undefined, query: string, text: (item: T) => string | undefined): T[] {
  const needle = query.trim().toLowerCase()
  return useMemo(() => {
    const list = items ?? []
    return needle ? list.filter(item => (text(item) ?? '').toLowerCase().includes(needle)) : list
    // `text` is an inline accessor that changes identity every render; the
    // result only depends on the items and the query.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, needle])
}
