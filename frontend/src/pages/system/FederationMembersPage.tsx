import { useState } from 'react'
import { Search } from 'lucide-react'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { DataGrid, DataGridPaginationBar } from '@loykin/gridkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { FilterInput } from '@loykin/filter-input'
import { federationMemberColumns } from '@/features/federation/columns'
import { FederationMemberDetailPanel } from '@/features/federation/components/FederationMemberDetailPanel'
import { useFederationMembersPaged } from '@/features/federation/hooks'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { useTextFilter } from '@/shared/hooks/useTextFilter'

const PAGE_SIZE = 20

// A monitoring list: the connection state is polled, so the grid takes no
// isLoading (polling.md) and updates in place.
function FederationMembersPageInner() {
  const { open } = useSidePanel()
  const [pageIndex, setPageIndex] = useState(0)
  const query = useFederationMembersPaged(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const total = query.data?.total ?? 0
  const [idFilter, setIdFilter] = useState('')
  // Filters only the current page, the same accepted trade-off as UsersPage.
  const filtered = useTextFilter(query.data?.items, idFilter, m => m.id)

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['System', 'Federation Members']} />} />}
      title="Federation Members"
      description="The Members this Home operates and whether each one is connected. A Member that is not connected cannot own new projects or serve its settings."
    >
      <DataBodyTemplate.Body>
        <DataBodyTemplate.Resource
          toolbarLeft={
            <div className="w-48">
              <FilterInput
                config={{
                  key: 'federationMemberSearch',
                  type: 'text',
                  placeholder: 'Search Members…',
                  display: { size: 'sm', leadingIcon: <Search /> },
                }}
                value={idFilter}
                onChange={v => setIdFilter(typeof v === 'string' ? v : '')}
              />
            </div>
          }
          notice={query.isError && (
            <QueryErrorNotice
              message="Failed to load Members"
              error={query.error}
              onRetry={() => void query.refetch()}
            />
          )}
        >
          <DataGrid
            data={filtered}
            columns={federationMemberColumns}
            emptyMessage={query.isError ? undefined : 'No Members yet.'}
            tableWidthMode="fill-last"
            rowHeight={44}
            rowCursor
            onRowClick={(member) => open(<FederationMemberDetailPanel id={member.id} />, { size: 480 })}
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
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function FederationMembersPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <FederationMembersPageInner />
    </SidePanelProvider>
  )
}
