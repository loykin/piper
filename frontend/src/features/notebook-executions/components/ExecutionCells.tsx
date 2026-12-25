import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import type { useExecutionCells } from '../hooks'
import { CellOutput } from './CellOutput'

/** The cells an execution runs or ran, complete and as written, each with its outputs, or why they cannot be shown. */
export function ExecutionCells({ query }: { query: ReturnType<typeof useExecutionCells> }) {
  if (query.data) {
    const { edit_mode: mode, cells } = query.data
    const label = mode === 'append' ? 'Append a cell' : mode === 'replace' ? `Replace cell ${cells[0].index + 1}` : 'Whole notebook'
    return (
      <div className="space-y-3">
        <p className="text-xs text-muted-foreground">{label}</p>
        {cells.map(cell => (
          <div key={cell.index} className="space-y-1">
            <pre className="overflow-x-auto rounded border border-border bg-muted/30 p-2 text-xs leading-5">{cell.source}</pre>
            {cell.outputs?.map((output, i) => <CellOutput key={i} output={output} />)}
          </div>
        ))}
      </div>
    )
  }
  if (query.isError) {
    return <QueryErrorNotice message="The cells cannot be shown" error={query.error} onRetry={() => void query.refetch()} />
  }
  return <p className="text-xs text-muted-foreground">Loading…</p>
}
