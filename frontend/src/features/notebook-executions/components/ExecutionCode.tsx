import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import type { useExecutionCode } from '../hooks'

/** The code an approval would run, complete and as written, or why it cannot be shown. */
export function ExecutionCode({ query }: { query: ReturnType<typeof useExecutionCode> }) {
  if (query.data) {
    const { edit_mode: mode, cells } = query.data
    const label = mode === 'append' ? 'Append a cell' : mode === 'replace' ? `Replace cell ${cells[0].index + 1}` : 'Whole notebook'
    return (
      <div className="space-y-3">
        <p className="text-xs text-muted-foreground">{label}</p>
        {cells.map(cell => (
          <pre key={cell.index} className="overflow-x-auto rounded border border-border bg-muted/30 p-2 text-xs leading-5">{cell.source}</pre>
        ))}
      </div>
    )
  }
  if (query.isError) {
    return <QueryErrorNotice message="The code cannot be shown" error={query.error} onRetry={() => void query.refetch()} />
  }
  return <p className="text-xs text-muted-foreground">Loading…</p>
}
