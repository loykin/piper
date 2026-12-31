import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { useExperiments } from '@/features/runs/hooks'
import { ExperimentDetailPanel } from '@/features/runs/components/ExperimentDetailPanel'
import { experimentColumns } from '@/features/runs/columns'
import { useProjectId } from '@/features/projects/context'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { CreateButton } from '@/shared/components/CreateButton'
import { useCan } from '@/features/projects/access'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function ExperimentsPageInner() {
  const { open } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const list = useListState()
  const query = useExperiments(list.query)

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Experiments"
      description="Grouped sweep runs. Click an experiment to compare runs by params and metrics."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={experimentColumns}
          sorts={['name', 'runs', 'success', 'failed', 'running', 'latest']}
          noun="experiments"
          toolbarRight={can('POST /pipeline-templates/{id}/sweep') && <CreateButton noun="Sweep" to={`/projects/${projectId}/experiments/new`} />}
          onRowClick={row => open(<ExperimentDetailPanel experiment={row.name} />, { size: 800 })}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function ExperimentsPage() {
  return (
    <SidePanelProvider defaultSize={800} defaultMinSize={580} defaultMaxSize={1200}>
      <ExperimentsPageInner />
    </SidePanelProvider>
  )
}
