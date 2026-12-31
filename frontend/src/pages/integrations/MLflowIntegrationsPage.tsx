import { useMemo } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { useCan } from '@/features/projects/access'
import { MLflowIntegrationDetailPanel } from '@/features/mlflow/components/MLflowIntegrationDetailPanel'
import { MLflowExportOffNotice } from '@/features/mlflow/components/MLflowExportOffNotice'
import { mlflowKeys, useMLflowIntegrations } from '@/features/mlflow/hooks'
import type { MLflowIntegrationDetail } from '@/features/mlflow/types'
import StatusBadge from '@/shared/components/StatusBadge'
import { useProjectId } from '@/features/projects/context'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { CreateButton } from '@/shared/components/CreateButton'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function MLflowIntegrationsPageInner() {
  const projectId = useProjectId()
  const { open } = useSidePanel()
  const queryClient = useQueryClient()
  const can = useCan()
  const list = useListState()
  const query = useMLflowIntegrations(list.query)
  const columns = useMemo<DataGridColumnDef<MLflowIntegrationDetail>[]>(() => [
    { accessorKey: 'name', header: 'Name' },
    { accessorKey: 'tracking_uri', header: 'Tracking host', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.tracking_uri}</span> },
    { id: 'scope', header: 'Export', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.export_pipelines ? 'Pipelines' : 'None'}</span> },
    { id: 'state', header: 'Status', cell: ({ row }) => <StatusBadge status={row.original.enabled ? 'enabled' : 'disabled'} /> },
    { id: 'backlog', header: 'Backlog', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.pending_events} pending · {row.original.dead_events} dead</span> },
    { id: 'default', header: 'Default', cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.default ? 'Yes' : 'No'}</span> },
  ], [])

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['MLflow']} />} />}
      title="MLflow Integrations"
      description="Export Piper run state to a project-scoped MLflow Tracking Server."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={columns}
          sorts={['name', 'tracking_uri']}
          noun="MLflow integrations"
          searchPlaceholder="Search integrations…"
          toolbarRight={can('POST /mlflow-integrations') && <CreateButton noun="MLflow Integration" to={`/projects/${projectId}/integrations/mlflow/new`} />}
          notice={<MLflowExportOffNotice className="mb-4" />}
          onRowClick={item => { queryClient.setQueryData(mlflowKeys.detail(projectId, item.id), item); open(<MLflowIntegrationDetailPanel id={item.id} />, { size: 560 }) }}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function MLflowIntegrationsPage() {
  return <SidePanelProvider defaultSize={560} defaultMinSize={420} defaultMaxSize={900}><MLflowIntegrationsPageInner /></SidePanelProvider>
}
