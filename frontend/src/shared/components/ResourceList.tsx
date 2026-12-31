import { useEffect, useMemo, useState, type ComponentProps, type ReactNode } from 'react'
import { Search } from 'lucide-react'
import type { UseQueryResult } from '@tanstack/react-query'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate } from '@loykin/designkit'
import { FilterInput } from '@loykin/filter-input'
import type { Paged } from '@/lib/api'
import type { ListState } from '@/shared/hooks/useListState'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { hasMutationError } from '@/shared/mutationErrors'

const NO_ROWS: never[] = []

interface ResourceListProps<T extends object> {
  list: ListState
  /** The page `list.query` asks for. */
  query: UseQueryResult<Paged<T>>
  columns: DataGridColumnDef<T>[]
  /** The ids of the columns the server sorts by; only their headers are clickable. */
  sorts?: readonly string[]
  /** What the rows are, plural and in lower case: "alert rules". */
  noun: string
  onRowClick: (row: T) => void
  searchPlaceholder?: string
  /** Shown when the list has no row at all; "No <noun> yet." when left out. */
  empty?: ReactNode
  /** Beside the search box. */
  filters?: ReactNode
  /** Whether `filters` leave rows out, so that no row does not mean an empty list. */
  filtered?: boolean
  toolbarRight?: ReactNode
  /** The mutations of the rows, whose errors show above the list. */
  mutations?: ComponentProps<typeof MutationErrors>['of']
  notice?: ReactNode
  aboveFooter?: ReactNode
  rowHeight?: number
  /** More of the grid, for a list that needs it. */
  grid?: Partial<ComponentProps<typeof DataGrid<T>>>
}

/**
 * A list of the server: the search box, the rows, their order and the pages,
 * all of the server's answer to `list.query`. Render it in a
 * `DataBodyTemplate.Body` or `.Tab`.
 */
export function ResourceList<T extends object>({
  list, query, columns, sorts = [], noun, onRowClick, searchPlaceholder = `Search ${noun}…`, empty,
  filters, filtered = false, toolbarRight, mutations = [], notice, aboveFooter, rowHeight = 44, grid,
}: ResourceListProps<T>) {
  const { limit, offset, search, sort } = list.query
  const { setPageIndex } = list
  const pageIndex = offset / limit
  const total = query.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / limit))

  // Rows may go while a page is open: the last page that is left takes its place.
  const beyond = query.isSuccess && !query.isPlaceholderData && pageIndex >= pageCount
  useEffect(() => {
    if (beyond) setPageIndex(pageCount - 1)
  }, [beyond, pageCount, setPageIndex])

  // The grid reads its first order once. An order that did not come from its
  // own header (a link, the menu) starts it anew.
  const [order, setOrder] = useState({ sort, chosen: sort, start: 0 })
  if (order.sort !== sort) setOrder({ sort, chosen: sort, start: order.start + (order.chosen === sort ? 0 : 1) })
  function chooseOrder(next: string) {
    setOrder(current => ({ ...current, chosen: next }))
    list.setSort(next)
  }

  const sortable = sorts.join()
  const gridColumns = useMemo(() => {
    const names = sortable.split(',')
    return columns.map(column => {
      const id = column.id ?? ('accessorKey' in column ? String(column.accessorKey) : '')
      // An accessor is what lets the grid offer the sort; the server does it.
      return names.includes(id)
        ? { ...column, id, ...('accessorKey' in column ? {} : { accessorFn: (row: T) => (row as Record<string, unknown>)[id] }), enableSorting: true } as DataGridColumnDef<T>
        : { ...column, enableSorting: false }
    })
  }, [columns, sortable])

  const nothing = search || filtered ? `No ${noun} match.` : empty ?? `No ${noun} yet.`

  return (
    <DataBodyTemplate.Resource
      toolbarLeft={
        <div className="flex items-center gap-2">
          <div className="w-56">
            <FilterInput
              config={{ key: 'search', type: 'text', placeholder: searchPlaceholder, display: { size: 'sm', leadingIcon: <Search /> } }}
              value={list.text}
              onChange={value => list.setText(typeof value === 'string' ? value : '')}
            />
          </div>
          {filters}
        </div>
      }
      toolbarRight={toolbarRight}
      notice={(query.isError || hasMutationError(mutations) || notice) && (
        <>
          {query.isError && (
            <QueryErrorNotice message={`Failed to load ${noun}`} error={query.error} onRetry={() => void query.refetch()} />
          )}
          <MutationErrors of={mutations} />
          {notice}
        </>
      )}
    >
      <DataGrid<T>
        key={order.start}
        data={query.data?.items ?? NO_ROWS}
        columns={gridColumns}
        isLoading={query.isPending}
        emptyContent={!query.isError && (
          typeof nothing === 'string' ? <p className="py-12 text-center text-sm text-muted-foreground">{nothing}</p> : nothing
        )}
        tableWidthMode="fill-last"
        rowHeight={rowHeight}
        rowCursor
        onRowClick={onRowClick}
        manualSorting
        initialSorting={sort ? [{ id: sort.replace(/^-/, ''), desc: sort.startsWith('-') }] : []}
        onSortingChange={([first]) => chooseOrder(first ? `${first.desc ? '-' : ''}${first.id}` : '')}
        classNames={{ footer: 'pt-3' }}
        {...grid}
        pagination={{ pageSize: limit, pageIndex, pageCount, onPageChange: setPageIndex }}
        footer={table => (
          <div className="flex flex-col gap-2">
            {aboveFooter}
            <DataGridPaginationBar table={table} totalCount={total} />
          </div>
        )}
      />
    </DataBodyTemplate.Resource>
  )
}

/** A list with nothing in it, with a word on how to begin. */
export function EmptyList({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="py-12 text-center">
      <p className="text-sm text-muted-foreground">{title}</p>
      <p className="mt-1 text-xs text-muted-foreground/60">{children}</p>
    </div>
  )
}
