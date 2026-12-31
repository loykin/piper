import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from '@/lib/router'
import { MAX_ROWS, type ListQuery } from '@/lib/api'

const TYPING_PAUSE_MS = 300
const PAGE_SIZE = 20

export interface ListState {
  /** What to ask the server for. */
  query: Required<ListQuery>
  /** The text in the search box, which `query` follows after a pause in typing. */
  text: string
  setText: (text: string) => void
  setSort: (sort: string) => void
  /** A size other than the current one starts at the first page. */
  setPageIndex: (pageIndex: number, pageSize?: number) => void
  /** Another filter of the page, kept in the address too; '' is none. */
  filter: (name: string) => string
  setFilter: (name: string, value: string) => void
}

/**
 * The page, search and sort of a list, kept in the address, so a link, a
 * reload and Back show the same rows. One list per address: a page with tabs
 * drops the state of the tab it leaves.
 */
export function useListState({ defaultSort = '' } = {}): ListState {
  const [params, setParams] = useSearchParams()
  const search = params.get('search') ?? ''
  const sort = params.get('sort') ?? defaultSort
  const pageSize = Math.min(MAX_ROWS, Math.max(1, parseInt(params.get('size') ?? '', 10) || PAGE_SIZE))
  const pageIndex = Math.max(0, (parseInt(params.get('page') ?? '', 10) || 1) - 1)

  // The box and the address it was typed over. When the address changes to
  // something else than this box wrote (Back, a link), the box follows it.
  const [box, setBox] = useState({ text: search, address: search, written: search })
  if (box.address !== search) {
    setBox({ text: box.written === search ? box.text : search, address: search, written: search })
  }

  const latest = useRef({ params, setParams })
  useEffect(() => { latest.current = { params, setParams } })
  const write = useCallback((changes: Record<string, string>) => {
    const next = new URLSearchParams(latest.current.params)
    for (const [name, value] of Object.entries(changes)) {
      if (value) next.set(name, value)
      else next.delete(name)
    }
    latest.current.setParams(next, { replace: true })
  }, [])

  const { text } = box
  useEffect(() => {
    if (text === search) return
    const timer = setTimeout(() => {
      setBox(current => ({ ...current, written: text }))
      write({ search: text, page: '' })
    }, TYPING_PAUSE_MS)
    return () => clearTimeout(timer)
  }, [text, search, write])

  const setText = useCallback((typed: string) => setBox(current => ({ ...current, text: typed })), [])
  const setSort = useCallback((next: string) => write({ sort: next, page: '' }), [write])
  const setPageIndex = useCallback((index: number, size = pageSize) => write(size === pageSize
    ? { page: index > 0 ? String(index + 1) : '' }
    : { page: '', size: size === PAGE_SIZE ? '' : String(size) }), [write, pageSize])
  const setFilter = useCallback((name: string, value: string) => write({ [name]: value, page: '' }), [write])

  return {
    query: { limit: pageSize, offset: pageIndex * pageSize, search: search.trim(), sort },
    text,
    setText,
    setSort,
    setPageIndex,
    filter: name => params.get(name) ?? '',
    setFilter,
  }
}
