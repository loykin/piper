import { useMemo } from 'react'
import { useNavigate, useSearchParams } from '@/lib/router'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { getNotebookColumns } from '@/features/notebooks/columns'
import { NotebookDetailPanel } from '@/features/notebooks/components/NotebookDetailPanel'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import {
  useNotebooks, useNotebookVolumes,
  useStopNotebook, useStartNotebook,
} from '@/features/notebooks/hooks'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { CreateButton } from '@/shared/components/CreateButton'
import { DeleteNotebookDialog } from '@/features/notebooks/components/DeleteNotebookDialog'
import { NotebookHistoryDetailPanel } from '@/features/notebooks/components/NotebookHistoryDetailPanel'
import { notebookHistoryColumns } from '@/features/notebooks/columns'
import { useNotebookHistory } from '@/features/notebooks/hooks'
import { HistoryTab } from '@/shared/components/HistoryTab'
import { EmptyList, ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function ServersTab() {
  const navigate = useNavigate()
  const projectId = useProjectId()
  const { open, close } = useSidePanel()
  const can = useCan()
  const list = useListState()
  const query = useNotebooks(list.query)
  const released = useNotebookVolumes({ status: 'released', limit: 1 }).data
  const releasedText = released && `${released.total} released volume${released.total === 1 ? '' : 's'}`
  const canAttach = !!released?.total && can('POST /notebooks')

  const stopMutation = useStopNotebook()
  const startMutation = useStartNotebook()
  const { mutate: stop, isPending: stopping, variables: stoppingName } = stopMutation
  const { mutate: start, isPending: starting, variables: startingName } = startMutation
  const deleteTarget = useDeleteTarget<string>()
  const { requestDelete } = deleteTarget

  const busy = stopping ? (stoppingName ?? null)
    : starting ? (startingName ?? null)
    : null

  const handleStop   = (name: string) => stop(name)
  const handleStart  = (name: string) => start(name)
  const handleDelete = (name: string) => requestDelete(name)

  const columns = useMemo(
    () => getNotebookColumns(busy, handleStop, handleStart, handleDelete, projectId, can),
    [busy, handleDelete, can],
  )

  return (
    <>
      <ResourceList
        list={list}
        query={query}
        columns={columns}
        sorts={['name', 'status']}
        noun="notebooks"
        toolbarRight={can('POST /notebooks') && <CreateButton verb="Launch" noun="Notebook" to={`/projects/${projectId}/notebooks/new`} />}
        mutations={[stopMutation, startMutation]}
        empty={<EmptyList title="No notebooks yet.">{canAttach && `${releasedText} available — use Launch Notebook to attach one.`}</EmptyList>}
        onRowClick={row => open(<NotebookDetailPanel name={row.name} projectId={projectId} />, { size: 520 })}
        aboveFooter={canAttach && (
          <div className="text-xs text-muted-foreground">
            <Button
              type="button"
              variant="link"
              size="sm"
              className="h-auto p-0 text-xs"
              onClick={() => navigate(`/projects/${projectId}/notebooks/new?volume=${encodeURIComponent(released.items[0].id)}`)}
            >
              {releasedText} — Attach
            </Button>
          </div>
        )}
      />
      <DeleteNotebookDialog target={deleteTarget} onDeleted={() => void close()} />
    </>
  )
}

function NotebooksPageInner() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? 'servers'

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Notebooks"
      description="Jupyter notebook servers. Open launches a server in a new tab; History lists the runs that ended."
      activeTab={activeTab}
      onTabChange={tab => setSearchParams({ tab }, { replace: true })}
    >
      <DataBodyTemplate.Tab id="servers" label="Servers">
        <ServersTab />
      </DataBodyTemplate.Tab>
      <DataBodyTemplate.Tab id="history" label="History">
        <HistoryTab
          useEntries={useNotebookHistory}
          columns={notebookHistoryColumns}
          renderPanel={entry => <NotebookHistoryDetailPanel entry={entry} />}
          noun="server runs"
        />
      </DataBodyTemplate.Tab>
    </DataBodyTemplate>
  )
}

export default function NotebooksPage() {
  return (
    <SidePanelProvider defaultSize={520} defaultMinSize={380} defaultMaxSize={900}>
      <NotebooksPageInner />
    </SidePanelProvider>
  )
}
