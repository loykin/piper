import type { ReactNode } from 'react'
import type { UseQueryResult } from '@tanstack/react-query'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { useSidePanel } from '@loykin/side-panel'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'
import type { HistoryEntry } from '@/shared/history'
import type { ListQuery, Paged } from '@/lib/api'

interface HistoryTabProps<T extends HistoryEntry> {
  /** The owner's history hook. */
  useEntries: (query: ListQuery) => UseQueryResult<Paged<T>>
  columns: DataGridColumnDef<T>[]
  /** The detail panel of one entry, opened on row click. */
  renderPanel: (entry: T) => ReactNode
  /** Lower-case plural of what one entry is, e.g. "server runs". */
  noun: string
}

/** The ended instances of a long-running workload (Notebooks, Serving), as a tab of its page. */
export function HistoryTab<T extends HistoryEntry>({ useEntries, columns, renderPanel, noun }: HistoryTabProps<T>) {
  const { open } = useSidePanel()
  const list = useListState()
  return (
    <ResourceList
      list={list}
      query={useEntries(list.query)}
      columns={columns}
      sorts={['name', 'status', 'started_at', 'ended_at']}
      noun={noun}
      searchPlaceholder="Search history…"
      onRowClick={entry => open(renderPanel(entry), { size: 560 })}
    />
  )
}
