import { useState } from 'react'
import { ExternalLink, RefreshCw, Search, Square, Trash2 } from 'lucide-react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { IconButton } from '@/components/ui/icon-button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { FilterInput } from '@loykin/filter-input'
import { useServicesPaged, useServingHistoryPaged, useStopService, useRestartService } from '@/features/serving/hooks'
import { ServingDetailPanel } from '@/features/serving/components/ServingDetailPanel'
import { serviceColumns, serviceHistoryColumns } from '@/features/serving/columns'
import { ServingHistoryDetailPanel } from '@/features/serving/components/ServingHistoryDetailPanel'
import { HistoryTab } from '@/shared/components/HistoryTab'
import { useSearchParams } from '@/lib/router'
import { serviceActions } from '@/features/serving/actions'
import { RowActions } from '@/shared/components/RowActions'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { servicePredictURL, type Service } from '@/features/serving/api'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { useTextFilter } from '@/shared/hooks/useTextFilter'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'

const PAGE_SIZE = 20

function ServicesTab() {
  const { open, close } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const [pageIndex, setPageIndex] = useState(0)
  const servicesQuery = useServicesPaged(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const { data } = servicesQuery
  const total = data?.total ?? 0
  const { mutateAsync: stopService, isPending: stopping } = useStopService()
  const restart = useRestartService()
  const stopTarget = useDeleteTarget<Service>()
  const [nameFilter, setNameFilter] = useState('')
  // Filters only the current page — not server-side yet, same accepted
  // trade-off as CredentialsPage's kind filter.
  const filteredServices = useTextFilter(data?.items, nameFilter, s => s.name)

  const actionColumn: DataGridColumnDef<Service> = {
    id: 'actions',
    header: '',
    meta: { minWidth: 100 },
    cell: ({ row }) => {
      const svc = row.original
      const actions = serviceActions(svc.status)
      return (
        <RowActions className="justify-start">
          {svc.status === 'running' && can('ANY /services/predict/{path}') && (
            <Tooltip>
              <TooltipTrigger>
                <a
                  href={servicePredictURL(projectId, svc.name)}
                  target="_blank"
                  rel="noreferrer"
                  aria-label="Open"
                  onClick={e => e.stopPropagation()}
                  className="inline-flex size-7 items-center justify-center rounded-[min(var(--radius-md),12px)] text-primary hover:bg-muted"
                >
                  <ExternalLink size={16} />
                </a>
              </TooltipTrigger>
              <TooltipContent>Open</TooltipContent>
            </Tooltip>
          )}
          {actions.restart && can('POST /services/{name}/restart') && (
            <IconButton icon={<RefreshCw />} label={actions.restartLabel}
              onClick={e => { e.stopPropagation(); restart.mutate(svc.name) }} />
          )}
          {(actions.stop || actions.remove) && can('DELETE /services/{name}') && (
            <IconButton icon={actions.stop ? <Square /> : <Trash2 />} label={actions.stop ? 'Stop' : 'Delete'}
              onClick={e => {
                e.stopPropagation()
                stopTarget.requestDelete(svc)
              }}
              className="text-destructive hover:bg-destructive/10" />
          )}
        </RowActions>
      )
    },
  }

  const columns = [...serviceColumns, actionColumn]

  return (
    <>
      <DataBodyTemplate.Resource
        toolbarLeft={
          <div className="w-48">
            <FilterInput
              config={{
                key: 'serviceSearch',
                type: 'text',
                placeholder: 'Search services…',
                display: { size: 'sm', leadingIcon: <Search /> },
              }}
              value={nameFilter}
              onChange={v => setNameFilter(typeof v === 'string' ? v : '')}
            />
          </div>
        }
        toolbarRight={can('POST /services') && <CreateButton verb="Deploy" noun="Service" to={`/projects/${projectId}/serving/new`} />}
        notice={(servicesQuery.isError || restart.isError) && (
          <>
            {servicesQuery.isError && (
              <QueryErrorNotice
                message="Failed to load services"
                error={servicesQuery.error}
                onRetry={() => void servicesQuery.refetch()}
              />
            )}
            <MutationErrors of={[restart]} />
          </>
        )}
      >
        <DataGrid
          data={filteredServices}
          columns={columns}
          emptyContent={!servicesQuery.isError && (
            <div className="py-12 text-center">
              <p className="text-sm text-muted-foreground">No services yet.</p>
              <p className="mt-1 text-xs text-muted-foreground/60">
                Deploy a ModelService from a pipeline artifact.
              </p>
            </div>
          )}
          tableWidthMode="fill-last"
          rowHeight={48}
          rowCursor
          onRowClick={(row) => open(<ServingDetailPanel name={row.name} />, { size: 520 })}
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
      <ConfirmDialog
        open={stopTarget.open}
        onCancel={stopTarget.cancel}
        verb={stopTarget.target && !serviceActions(stopTarget.target.status).stop ? 'Delete' : 'Stop'}
        noun="service"
        description={stopTarget.target && !serviceActions(stopTarget.target.status).stop
          ? `"${stopTarget.target.name}" will be removed and recorded in History.`
          : `"${stopTarget.target?.name}" will stop serving requests immediately.`}
        error={stopTarget.error}
        pending={stopping}
        onConfirm={() => void stopTarget.confirm(async svc => {
          await stopService(svc.name)
          // A stopped service leaves this list (it moves to the History tab).
          void close()
        })}
      />
    </>
  )
}

function ServingPageInner() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? 'services'

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Serving"
      description="Model serving endpoints deployed from pipeline artifacts; History lists the deployments that ended."
      activeTab={activeTab}
      onTabChange={tab => setSearchParams({ ...Object.fromEntries(searchParams), tab }, { replace: true })}
    >
      <DataBodyTemplate.Tab id="services" label="Services">
        <ServicesTab />
      </DataBodyTemplate.Tab>
      <DataBodyTemplate.Tab id="history" label="History">
        <HistoryTab
          useEntries={useServingHistoryPaged}
          columns={serviceHistoryColumns}
          renderPanel={entry => <ServingHistoryDetailPanel entry={entry} />}
          noun="deployments"
        />
      </DataBodyTemplate.Tab>
    </DataBodyTemplate>
  )
}

export default function ServingPage() {
  return (
    <SidePanelProvider defaultSize={520} defaultMinSize={380} defaultMaxSize={900}>
      <ServingPageInner />
    </SidePanelProvider>
  )
}
