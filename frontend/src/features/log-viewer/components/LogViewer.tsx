import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useLogStream, useStatsCapabilities } from '../hooks'
import { toneFill, warningNotice } from '@/shared/status'
import { fmtTime } from '@/lib/format'

interface LogViewerProps {
  /** Heading above the log; left out where the section around it has one. */
  title?: string
  /** Address of the log's SSE stream. */
  streamURL: string
  /** A new value reads the log again (see useLogStream). */
  reloadKey: string | number | undefined
}

export function LogViewer({ title, streamURL, reloadKey }: LogViewerProps) {
  const { lines, done, error } = useLogStream(streamURL, reloadKey)
  const { data: stats } = useStatsCapabilities()
  // Some runtimes (Kubernetes) expose a container's output as one stream and
  // tag each line "combined". The stdout/stderr filter can't split those, so
  // it is offered only while every loaded line is stdout or stderr —
  // otherwise it would silently show "No output." for a stream that was
  // never split.
  const streamsSeparated = lines.every(line => line.stream === 'stdout' || line.stream === 'stderr')
  const [autoScroll, setAutoScroll] = useState(true)
  const [streamFilter, setStreamFilter] = useState<'all' | 'stdout' | 'stderr'>('all')
  const [logSearch, setLogSearch] = useState('')
  const logRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    // The log's own box, never the page around it.
    if (autoScroll) logRef.current?.scrollTo({ top: logRef.current.scrollHeight, behavior: 'smooth' })
  }, [lines, autoScroll])

  const visibleLogs = lines.filter((line) => {
    if (streamsSeparated && streamFilter !== 'all' && line.stream !== streamFilter) return false
    return !(logSearch && !line.line.toLowerCase().includes(logSearch.toLowerCase()))
  })

  return (
    <div className="flex flex-col gap-3">
      {title && (
        <h3 className="text-sm font-semibold text-foreground">
          {title}
          {!done && (
            <span className={`ml-2 inline-block h-2 w-2 rounded-full animate-pulse ${toneFill.info}`} />
          )}
        </h3>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {streamsSeparated && (
          <div className="flex overflow-hidden rounded border border-border text-xs">
            {(['all', 'stdout', 'stderr'] as const).map(s => (
              <Button
                key={s}
                type="button"
                size="sm"
                variant={streamFilter === s ? 'default' : 'ghost'}
                onClick={() => setStreamFilter(s)}
                className="h-7 rounded-none border-0 px-2.5 text-xs"
              >
                {s === 'all' ? 'All streams' : s}
              </Button>
            ))}
          </div>
        )}
        {!streamsSeparated && (
          <span className="text-xs text-muted-foreground">
            These logs do not separate stdout/stderr.
          </span>
        )}
        <Input
          value={logSearch}
          onChange={(e) => setLogSearch(e.target.value)}
          placeholder="Search logs"
          className="h-7 min-w-56 text-xs"
        />
        <label className="ml-auto inline-flex items-center gap-2 text-xs text-muted-foreground">
          <Switch checked={autoScroll} onCheckedChange={setAutoScroll} />
          Auto-scroll
        </label>
      </div>
      {error && <p className="text-sm text-destructive" role="alert">{error}</p>}
      {stats?.health.state === 'degraded' && (
        <p className={`${warningNotice} px-3 py-2 text-sm`} role="status">
          Statistics delivery is degraded. {stats.pending_bytes > 0 ? `${stats.pending_bytes} bytes are safely queued on this Member.` : 'The backend is unavailable.'}
        </p>
      )}

      <div ref={logRef} className="h-130 overflow-y-auto rounded-xl border border-border bg-muted/20 p-4 font-mono text-xs leading-5">
        {visibleLogs.length === 0 && (
          <span className="text-muted-foreground">{done ? 'No output.' : 'Waiting for logs…'}</span>
        )}
        {visibleLogs.map((line, index) => (
          <div
            key={index}
            className="flex gap-3 text-foreground"
          >
            <span className="w-20 shrink-0 select-none text-muted-foreground">
              {fmtTime(line.ts)}
            </span>
            <span className="break-all">{line.line}</span>
          </div>
        ))}
      </div>
    </div>
  )
}
