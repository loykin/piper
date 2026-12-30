import { useMemo, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Search } from 'lucide-react'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { FilterInput } from '@loykin/filter-input'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { useCan } from '@/features/projects/access'
import { MLflowIntegrationDetailPanel } from '@/features/mlflow/components/MLflowIntegrationDetailPanel'
import { MLflowExportOffNotice } from '@/features/mlflow/components/MLflowExportOffNotice'
import { mlflowKeys, useMLflowIntegrations } from '@/features/mlflow/hooks'
import type { MLflowIntegrationDetail } from '@/features/mlflow/types'
import StatusBadge from '@/shared/components/StatusBadge'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useProjectId } from '@/features/projects/context'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { CreateButton } from '@/shared/components/CreateButton'

const PAGE_SIZE = 20

function MLflowIntegrationsPageInner() {
  const projectId = useProjectId()
  const { open } = useSidePanel()
  const queryClient = useQueryClient()
  const can = useCan()
  const [pageIndex, setPageIndex] = useState(0)
  const [search, setSearch] = useState('')
  const query = useMLflowIntegrations(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const rows = useMemo(() => {
    const items = query.data?.items ?? []
    const needle = search.trim().toLowerCase()
    return needle
      ? items.filter(item => item.name.toLowerCase().includes(needle) || item.tracking_uri.toLowerCase().includes(needle))
      : items
  }, [query.data, search])
  const columns = useMemo<DataGridColumnDef<MLflowIntegrationDetail>[]>(() => [
    { accessorKey: 'name', header: 'Name' },
    { accessorKey: 'tracking_uri', header: 'Tracking host', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.tracking_uri}</span> },
    { id: 'scope', header: 'Export', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.export_pipelines ? 'Pipelines' : 'None'}</span> },
    { id: 'state', header: 'Status', cell: ({ row }) => <StatusBadge status={row.original.enabled ? 'enabled' : 'disabled'} /> },
    { id: 'backlog', header: 'Backlog', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.pending_events} pending · {row.original.dead_events} dead</span> },
    { id: 'default', header: 'Default', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.default ? 'Yes' : 'No'}</span> },
  ], [])
  const total = query.data?.total ?? 0

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['MLflow']} />} />}
      title="MLflow Integrations"
      description="Export Piper run state to a project-scoped MLflow Tracking Server."
    >
      <DataBodyTemplate.Body>
        <DataBodyTemplate.Resource
          toolbarLeft={<div className="w-56"><FilterInput config={{ key: 'mlflowSearch', type: 'text', placeholder: 'Search current page…', display: { size: 'sm', leadingIcon: <Search /> } }} value={search} onChange={value => setSearch(typeof value === 'string' ? value : '')} /></div>}
          toolbarRight={can('POST /mlflow-integrations') ? <CreateButton noun="MLflow Integration" to={`/projects/${projectId}/integrations/mlflow/new`} /> : undefined}
          notice={<>
            {query.isError && <QueryErrorNotice message="Failed to load MLflow integrations" error={query.error} onRetry={() => void query.refetch()} />}
            <MLflowExportOffNotice className="mb-4" />
          </>}
        >
          <DataGrid
            data={rows}
            columns={columns}
            isLoading={query.isLoading}
            emptyMessage={query.isError ? undefined : 'No MLflow integrations yet.'}
            tableWidthMode="fill-last"
            rowCursor
            onRowClick={item => { queryClient.setQueryData(mlflowKeys.detail(projectId, item.id), item); open(<MLflowIntegrationDetailPanel id={item.id} />, { size: 560 }) }}
            pagination={{ pageSize: PAGE_SIZE, pageIndex, pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)), onPageChange: setPageIndex }}
            footer={table => <DataGridPaginationBar table={table} totalCount={total} />}
          />
        </DataBodyTemplate.Resource>
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function MLflowIntegrationsPage() {
  return <SidePanelProvider defaultSize={560} defaultMinSize={420} defaultMaxSize={900}><MLflowIntegrationsPageInner /></SidePanelProvider>
}
