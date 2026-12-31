import { useState } from 'react'
import { useNavigate } from '@/lib/router'
import { useProjectId } from '@/features/projects/context'
import { X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { useAddExamplePipeline, usePipelines, useDeletePipeline } from '@/features/pipelines/hooks'
import { EXAMPLE_NAME } from '@/features/pipelines/example'
import { usePipelineColumns } from '@/features/pipelines/columns'
import { RunPipelineDialog } from '@/features/pipelines/components/RunPipelineDialog'
import { PipelineDetailPanel } from '@/features/pipelines/components/PipelineDetailPanel'
import type { PipelineTemplate } from '@/features/pipelines/types'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useCan } from '@/features/projects/access'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'

const VERSIONS_SHOWN = 10
/** The versions of one template, the newest first, below its row. */
function TemplateVersions({ name, columns, onOpen }: {
  name: string
  columns: DataGridColumnDef<PipelineTemplate>[]
  onOpen: (template: PipelineTemplate) => void
}) {
  const [pageIndex, setPageIndex] = useState(0)
  const query = usePipelines({ name, sort: '-version', limit: VERSIONS_SHOWN, offset: pageIndex * VERSIONS_SHOWN })
  const total = query.data?.total ?? 0
  return (
    <div className="border-l-2 border-border py-2 pl-4" role="group" aria-label={`Versions of ${name}`}>
      {query.isError && <QueryErrorNotice message="Failed to load the versions" error={query.error} onRetry={() => void query.refetch()} />}
      <DataGrid
        data={query.data?.items ?? []}
        columns={columns}
        isLoading={query.isPending}
        enableSorting={false}
        tableWidthMode="fill-last"
        rowHeight={40}
        rowCursor
        onRowClick={onOpen}
        pagination={{ pageSize: VERSIONS_SHOWN, pageIndex, pageCount: Math.max(1, Math.ceil(total / VERSIONS_SHOWN)), onPageChange: setPageIndex }}
        footer={table => total > VERSIONS_SHOWN && <DataGridPaginationBar table={table} totalCount={total} pageSizes={[VERSIONS_SHOWN]} />}
      />
    </div>
  )
}

function PipelinesListPageInner() {
  const navigate = useNavigate()
  const projectId = useProjectId()
  const can = useCan()
  const { open, close } = useSidePanel()
  const list = useListState()
  // Exactly one template: where a submit and a run request lead to.
  const filterName = list.filter('name')
  const query = usePipelines({ ...list.query, name: filterName, latest: true })
  const { mutateAsync: deletePipeline, isPending: deleting } = useDeletePipeline()
  const [runTarget, setRunTarget] = useState<PipelineTemplate | null>(null)
  const addExample = useAddExamplePipeline()
  // Offered until the project has it.
  const exampleMissing = usePipelines({ name: EXAMPLE_NAME, limit: 1 }).data?.total === 0

  const { target: deleteTarget, open: deleteOpen, error: deleteError, requestDelete, cancel: cancelDelete, confirm: confirmDeleteTarget } = useDeleteTarget<PipelineTemplate>()

  function confirmDelete() {
    return confirmDeleteTarget(async t => {
      await deletePipeline(t.id)
      void close()
    })
  }

  function openDeploy(t: PipelineTemplate) {
    navigate(`/projects/${projectId}/pipelines/${t.id}/deploy`)
  }

  function openNewVersionFrom(t: PipelineTemplate) {
    navigate(`/projects/${projectId}/pipelines/editor?from_version=${encodeURIComponent(t.id)}`)
  }

  function openDetail(t: PipelineTemplate) {
    open(
      <PipelineDetailPanel
        id={t.id}
        onRun={setRunTarget}
        onDeploy={openDeploy}
        onNewVersion={openNewVersionFrom}
        onDelete={requestDelete}
      />,
      { size: 520 },
    )
  }

  const { templates, versions } = usePipelineColumns({
    onRun: setRunTarget,
    onDeploy: openDeploy,
    onNewVersion: openNewVersionFrom,
    onDelete: requestDelete,
  })

  return (
    <>
      <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
        title="Pipeline Templates"
        description="Each submit adds a version to its template. Open a row's arrow for the earlier ones."
      >
        <DataBodyTemplate.Body>
          <ResourceList
            list={list}
            query={query}
            columns={templates}
            sorts={['name', 'version', 'created_at']}
            noun="pipeline templates"
            searchPlaceholder="Search templates…"
            filtered={!!filterName}
            filters={filterName && (
              <Button variant="outline" size="sm" onClick={() => list.setFilter('name', '')}>
                Only “{filterName}” <X size={14} className="ml-1.5" aria-label="Show All Templates" />
              </Button>
            )}
            toolbarRight={can('POST /pipeline-templates') && (
              <>
                {exampleMissing && (
                  <Button variant="outline" size="sm" disabled={addExample.isPending} onClick={() => addExample.mutate()}>
                    {addExample.isPending ? 'Adding…' : 'Add Example'}
                  </Button>
                )}
                <CreateButton noun="Template" to={`/projects/${projectId}/pipelines/editor`} />
              </>
            )}
            mutations={[addExample]}
            onRowClick={openDetail}
            grid={{
              getRowId: row => row.name,
              renderDetailRow: row => <TemplateVersions name={row.original.name} columns={versions} onOpen={openDetail} />,
            }}
          />
        </DataBodyTemplate.Body>
      </DataBodyTemplate>

      <RunPipelineDialog
        template={runTarget}
        onClose={() => setRunTarget(null)}
        onStarted={runId => navigate(`/projects/${projectId}/runs/${runId}`)}
      />

      <ConfirmDialog
        open={deleteOpen}
        onCancel={cancelDelete}
        verb="Delete"
        noun="pipeline template"
        description={<>"{deleteTarget?.name}" v{deleteTarget?.version} and its snapshot will be permanently deleted.</>}
        error={deleteError}
        pending={deleting}
        onConfirm={() => void confirmDelete()}
      />
    </>
  )
}

export default function PipelinesListPage() {
  return (
    <SidePanelProvider defaultSize={520} defaultMinSize={380} defaultMaxSize={900}>
      <PipelinesListPageInner />
    </SidePanelProvider>
  )
}
