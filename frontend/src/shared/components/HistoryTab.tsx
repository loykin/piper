import { useState, type ReactNode } from 'react'
import { Search } from 'lucide-react'
import type { UseQueryResult } from '@tanstack/react-query'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { FilterInput } from '@loykin/filter-input'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import type { HistoryEntry } from '@/shared/history'
import type { Paged } from '@/lib/api'

const PAGE_SIZE = 20
const NO_ENTRIES: never[] = []

interface HistoryTabProps<T extends HistoryEntry> {
  /** The owner's paged history hook; the name filter is applied by the server. */
  useEntries: (name: string, limit: number, offset: number) => UseQueryResult<Paged<T>>
  columns: DataGridColumnDef<T>[]
  /** The detail panel of one entry, opened on row click. */
  renderPanel: (entry: T) => ReactNode
  /** Lower-case plural of what one entry is, e.g. "server runs". */
  noun: string
}

/**
 * The History tab of a long-running workload's page (Notebooks, Serving):
 * a paged list of ended instances with a server-side name filter, and a
 * detail panel per row. Render it as a `DataBodyTemplate.Tab`'s child, under
 * the page's `SidePanelProvider`.
 */
export function HistoryTab<T extends HistoryEntry>({ useEntries, columns, renderPanel, noun }: HistoryTabProps<T>) {
  const { open } = useSidePanel()
  const [pageIndex, setPageIndex] = useState(0)
  const [nameFilter, setNameFilter] = useState('')
  const query = useEntries(nameFilter.trim(), PAGE_SIZE, pageIndex * PAGE_SIZE)
  const { data } = query
  const total = data?.total ?? 0

  return (
    <DataBodyTemplate.Resource
      toolbarLeft={
        <div className="w-48">
          <FilterInput
            config={{
              key: 'historySearch',
              type: 'text',
              placeholder: 'Search history…',
              display: { size: 'sm', leadingIcon: <Search /> },
            }}
            value={nameFilter}
            onChange={v => { setNameFilter(typeof v === 'string' ? v : ''); setPageIndex(0) }}
          />
        </div>
      }
      notice={query.isError && (
        <QueryErrorNotice
          message={`Failed to load ${noun}`}
          error={query.error}
          onRetry={() => void query.refetch()}
        />
      )}
    >
      <DataGrid
        data={data?.items ?? NO_ENTRIES}
        columns={columns}
        isLoading={query.isPending && data === undefined}
        emptyMessage={query.isError ? undefined : `No ${noun} yet.`}
        tableWidthMode="fill-last"
        rowHeight={44}
        rowCursor
        onRowClick={(entry) => open(renderPanel(entry), { size: 560 })}
        classNames={{ footer: 'pt-3' }}
        pagination={{
          pageSize: PAGE_SIZE,
          pageIndex,
          pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)),
          onPageChange: setPageIndex,
        }}
        footer={(table) => <DataGridPaginationBar table={table} totalCount={total} />}
      />
    </DataBodyTemplate.Resource>
  )
}
