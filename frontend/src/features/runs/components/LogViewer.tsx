// runs feature — Log viewer component
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useProjectSystemSettings } from '@/features/system/hooks'
import { useRunLogs, useStatsCapabilities } from '../hooks'
import { toneFill, toneText, warningNotice } from '@/shared/status'
import { fmtTime } from '@/lib/format'

interface LogViewerProps {
  runId: string
  stepId: string | null
}

export function LogViewer({ runId, stepId }: LogViewerProps) {
  const { lines, done, error } = useRunLogs(runId, stepId)
  const { data: stats } = useStatsCapabilities()
  const { data: systemSettings } = useProjectSystemSettings()
  // Kubernetes exposes container logs as a single combined stream — the
  // k8s runtime tags every line "combined" (internal/k8sruntime/pipeline/runtime.go),
  // unlike docker/baremetal, which tag "stdout"/"stderr" separately. The
  // stdout/stderr filter can't do anything useful there, so hide it rather
  // than let it silently show "No output." for a stream that was never split.
  const streamsSeparated = systemSettings?.runtime.type !== 'k8s'
  const [autoScroll, setAutoScroll] = useState(true)
  const [streamFilter, setStreamFilter] = useState<'all' | 'stdout' | 'stderr'>('all')
  const [logSearch, setLogSearch] = useState('')
  const logEndRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!autoScroll) return
    logEndRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [lines, autoScroll])

  const visibleLogs = lines.filter((line) => {
    if (streamFilter !== 'all' && line.stream !== streamFilter) return false
    return !(logSearch && !line.line.toLowerCase().includes(logSearch.toLowerCase()))
  })

  if (!stepId) return null

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold text-foreground">
          {stepId}
          {!done && (
            <span className={`ml-2 inline-block h-2 w-2 rounded-full animate-pulse ${toneFill.info}`} />
          )}
        </h3>
      </div>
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
            This runtime does not separate stdout/stderr.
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
      {stats?.degraded && (
        <p className={`${warningNotice} px-3 py-2 text-sm`} role="status">
          Statistics delivery is degraded. {stats.pending_bytes > 0 ? `${stats.pending_bytes} bytes are safely queued on this Member.` : 'The backend is unavailable.'}
        </p>
      )}

      <div className="h-130 overflow-y-auto rounded-xl border border-border bg-muted/20 p-4 font-mono text-xs leading-5">
        {visibleLogs.length === 0 && (
          <span className="text-muted-foreground">{done ? 'No output.' : 'Waiting for logs…'}</span>
        )}
        {visibleLogs.map((line, index) => (
          <div
            key={index}
            className={`flex gap-3 ${line.stream === 'stderr' ? toneText.danger : 'text-foreground'}`}
          >
            <span className="w-20 shrink-0 select-none text-muted-foreground">
              {fmtTime(line.ts)}
            </span>
            <span className="break-all">{line.line}</span>
          </div>
        ))}
        <div ref={logEndRef} />
      </div>
    </div>
  )
}
