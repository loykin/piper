import { ExternalLink, RefreshCw, Trash2 } from 'lucide-react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { IconButton } from '@/components/ui/icon-button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { useServices, useServingHistory, useDeleteService, useRestartService } from '@/features/serving/hooks'
import { ServingDetailPanel } from '@/features/serving/components/ServingDetailPanel'
import { serviceColumns, serviceHistoryColumns } from '@/features/serving/columns'
import { ServingHistoryDetailPanel } from '@/features/serving/components/ServingHistoryDetailPanel'
import { HistoryTab } from '@/shared/components/HistoryTab'
import { useSearchParams } from '@/lib/router'
import { deleteDescription, serviceActions } from '@/features/serving/actions'
import { RowActions } from '@/shared/components/RowActions'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { servicePredictURL, type Service } from '@/features/serving/api'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { EmptyList, ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function ServicesTab() {
  const { open, close } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const list = useListState()
  const query = useServices(list.query)
  const { mutateAsync: deleteService, isPending: deleting } = useDeleteService()
  const restart = useRestartService()
  const deleteTarget = useDeleteTarget<Service>()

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
          {can('DELETE /services/{name}') && (
            <IconButton icon={<Trash2 />} label="Delete"
              onClick={e => {
                e.stopPropagation()
                deleteTarget.requestDelete(svc)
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
      <ResourceList
        list={list}
        query={query}
        columns={columns}
        sorts={['name', 'status', 'artifact', 'namespace', 'updated_at']}
        noun="services"
        toolbarRight={can('POST /services') && <CreateButton verb="Deploy" noun="Service" to={`/projects/${projectId}/serving/new`} />}
        mutations={[restart]}
        empty={<EmptyList title="No services yet.">Deploy a ModelService from a pipeline artifact.</EmptyList>}
        rowHeight={48}
        onRowClick={row => open(<ServingDetailPanel name={row.name} />, { size: 520 })}
      />
      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun="service"
        description={deleteDescription(deleteTarget.target?.name ?? '')}
        error={deleteTarget.error}
        pending={deleting}
        onConfirm={() => void deleteTarget.confirm(async svc => {
          await deleteService(svc.name)
          // It leaves this list (it moves to the History tab).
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
      onTabChange={tab => setSearchParams({ tab }, { replace: true })}
    >
      <DataBodyTemplate.Tab id="services" label="Services">
        <ServicesTab />
      </DataBodyTemplate.Tab>
      <DataBodyTemplate.Tab id="history" label="History">
        <HistoryTab
          useEntries={useServingHistory}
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
