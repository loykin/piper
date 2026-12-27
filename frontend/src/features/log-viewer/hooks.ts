import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import * as api from './api'
import type { LogLine } from './types'
import { useProjectId } from '@/features/projects/context'
import { backgroundPolling } from '@/lib/query'

export const logKeys = {
  statsCapabilities: (projectId: string) => ['logs', projectId, 'stats-capabilities'] as const,
}

export function useStatsCapabilities() {
  const projectId = useProjectId()
  return useQuery({
    queryKey: logKeys.statsCapabilities(projectId),
    queryFn: () => api.getStatsCapabilities(projectId),
    enabled: !!projectId,
    ...backgroundPolling(5000),
  })
}

/**
 * The log at `streamURL`, followed over SSE. The stream ends with what writes
 * it, so a new `reloadKey` (a step's attempt, a service's last status write)
 * opens it again.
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
    const connect = () => {
      if (closed) return
      es = new EventSource(cursor ? `${streamURL}?cursor=${encodeURIComponent(cursor)}` : streamURL)
      es.onopen = () => setError(null)
      es.onmessage = (ev) => {
        if (ev.lastEventId) cursor = ev.lastEventId
        try {
          const line = JSON.parse(ev.data as string) as LogLine
          setLines(prev => [...prev, line])
        } catch {
          return // skip a malformed log line; the stream carries on
        }
      }
      es.addEventListener('done', () => { setDone(true); es?.close() })
      es.addEventListener('stats_error', (event) => {
        try {
          const payload = JSON.parse((event as MessageEvent<string>).data) as { message?: string }
          setError(payload.message ?? 'The statistics backend is unavailable.')
        } catch {
          setError('The statistics backend is unavailable.')
        }
        es?.close()
        retry = setTimeout(connect, 2000)
      })
      es.onerror = () => setError(prev => prev ?? 'The log stream was disconnected.')
    }
    connect()
    return () => { closed = true; es?.close(); if (retry) clearTimeout(retry) }
  }, [streamURL, reloadKey])

  return { lines, done, error }
}
