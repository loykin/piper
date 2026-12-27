import { useEffect, useState } from 'react'
import type { LogLine } from './types'

/** How long lines that arrive together are gathered before the log renders. */
const renderInterval = 100

/**
 * The log at `streamURL`, followed over SSE. The stream ends with what writes
 * it, so a new `reloadKey` (a step's attempt, a service's last status write)
 * opens it again. A reconnect goes on after the last line.
 */
export function useLogStream(streamURL: string, reloadKey: string | number | undefined) {
  const [lines, setLines] = useState<LogLine[]>([])
  const [done, setDone] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    setLines([])
    setDone(false)
    setError(null)

    let closed = false
    let cursor = ''
    let es: EventSource | null = null
    let retry: ReturnType<typeof setTimeout> | null = null
    let arrived: LogLine[] = []
    let render: ReturnType<typeof setTimeout> | null = null
    const show = () => {
      if (render) clearTimeout(render)
      render = null
      const batch = arrived
      arrived = []
      if (batch.length > 0) setLines(prev => [...prev, ...batch])
    }
    const connect = () => {
      if (closed) return
      es = new EventSource(cursor ? `${streamURL}${streamURL.includes('?') ? '&' : '?'}cursor=${encodeURIComponent(cursor)}` : streamURL)
      es.onopen = () => setError(null)
      es.onmessage = (ev) => {
        if (ev.lastEventId) cursor = ev.lastEventId
        try {
          arrived.push(JSON.parse(ev.data as string) as LogLine)
          render ??= setTimeout(show, renderInterval)
        } catch {
          return // skip a malformed log line; the stream carries on
        }
      }
      // The stored log follows, whole, in place of the lines read live.
      es.addEventListener('reset', () => { arrived = []; setLines([]) })
      es.addEventListener('done', () => { show(); setDone(true); es?.close() })
      es.addEventListener('stats_error', (event) => {
        try {
          const payload = JSON.parse((event as MessageEvent<string>).data) as { message?: string }
          setError(payload.message ?? 'The log is unavailable.')
        } catch {
          setError('The log is unavailable.')
        }
        es?.close()
        retry = setTimeout(connect, 2000)
      })
      es.onerror = () => setError(prev => prev ?? 'The log stream was disconnected.')
    }
    connect()
    return () => { closed = true; es?.close(); if (retry) clearTimeout(retry); if (render) clearTimeout(render) }
  }, [streamURL, reloadKey])

  return { lines, done, error }
}
