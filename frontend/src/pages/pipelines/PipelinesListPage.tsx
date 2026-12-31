import { useState } from 'react'
import { useNavigate, useSearchParams } from '@/lib/router'
import { useProjectId } from '@/features/projects/context'
import { Search, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { FilterInput } from '@loykin/filter-input'
import { DataGrid, DataGridPaginationBar, type Row } from '@loykin/gridkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { useAddExamplePipeline, usePipelines, usePipelinesPaged, useDeletePipeline } from '@/features/pipelines/hooks'
import { EXAMPLE_NAME } from '@/features/pipelines/example'
import { usePipelineColumns } from '@/features/pipelines/columns'
import { RunPipelineDialog } from '@/features/pipelines/components/RunPipelineDialog'
import { PipelineDetailPanel } from '@/features/pipelines/components/PipelineDetailPanel'
import type { PipelineTemplate } from '@/features/pipelines/types'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { hasMutationError } from '@/shared/mutationErrors'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { useTextFilter } from '@/shared/hooks/useTextFilter'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useCan } from '@/features/projects/access'

const PAGE_SIZE = 20
const ROW_HEIGHT = 44

// GridKit's rowHeight leaves group rows at 33px, so the header brings the height itself.
function GroupHeader({ row }: { row: Row<PipelineTemplate> }) {
  const first = row.subRows[0]?.original
  const name = first?.name ?? '—'
  const description = first?.description
  const count = row.subRows.length
  return (
    <button
      type="button"
      onClick={row.getToggleExpandedHandler()}
      aria-expanded={row.getIsExpanded()}
      className="flex cursor-pointer items-center"
      style={{ height: ROW_HEIGHT - 1 }} // the row adds its border
    >
      <span className="flex items-baseline gap-2">
        <span className="font-medium text-foreground">{name}</span>
        {description && <span className="text-xs text-muted-foreground">{description}</span>}
        <span className="text-xs font-normal text-muted-foreground">{count} version{count !== 1 ? 's' : ''}</span>
      </span>
    </button>
  )
}

function PipelinesListPageInner() {
  const navigate = useNavigate()
  const projectId = useProjectId()
  const can = useCan()
  const { open, close } = useSidePanel()
  const [searchParams, setSearchParams] = useSearchParams()
  const filterName = searchParams.get('name') ?? ''
  const [pageIndex, setPageIndex] = useState(0)

  const {
    data: templateData,
    error: loadError,
    isError: loadFailed,
    isLoading: templatesLoading,
    refetch: refetchTemplates,
  } = usePipelinesPaged(filterName || undefined, PAGE_SIZE, pageIndex * PAGE_SIZE)
  const total = templateData?.total ?? 0
  const initialLoadFailed = loadFailed && templateData === undefined
  const [searchFilter, setSearchFilter] = useState('')
  // Filters only the current page — not server-side yet, same accepted
  // trade-off as CredentialsPage's kind filter. Separate from `filterName`
  // (the ?name= URL param), which is an exact-match server-side filter used
  // by the "jump back to this template after create" flow, not a search box.
  const filteredTemplates = useTextFilter(templateData?.items, searchFilter, t => t.name)
  const { mutateAsync: deletePipeline, isPending: deleting } = useDeletePipeline()
  const [runTarget, setRunTarget] = useState<PipelineTemplate | null>(null)
  const addExample = useAddExamplePipeline()
  // Offered until the project has it.
  const exampleMissing = usePipelines(EXAMPLE_NAME).data?.length === 0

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

  const columns = usePipelineColumns({
    onRun: setRunTarget,
    onDeploy: openDeploy,
    onNewVersion: openNewVersionFrom,
    onDelete: requestDelete,
  })

  return (
    <>
      <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
        title="Pipeline Templates"
        description="Each submit creates a new versioned snapshot. Deploy to schedule or run on demand."
      >
        <DataBodyTemplate.Body>
          <DataBodyTemplate.Resource
            toolbarLeft={
              <div className="flex items-center gap-2">
              {/* The "jump back after submit" ?name= filter is server-side
                  and exact; show it so the list is not silently partial. */}
              {filterName && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setPageIndex(0)
                    const next = new URLSearchParams(searchParams)
                    next.delete('name')
                    setSearchParams(next, { replace: true })
                  }}
                >
                  Only “{filterName}” <X size={14} className="ml-1.5" aria-label="Show All Templates" />
                </Button>
              )}
              <div className="w-48">
                <FilterInput
                  config={{
                    key: 'templateSearch',
                    type: 'text',
                    placeholder: 'Search templates…',
                    display: { size: 'sm', leadingIcon: <Search /> },
                  }}
                  value={searchFilter}
                  onChange={v => setSearchFilter(typeof v === 'string' ? v : '')}
                />
              </div>
              </div>
            }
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
            notice={(initialLoadFailed || hasMutationError([addExample])) && (
              <>
                {initialLoadFailed && (
                  <QueryErrorNotice
                    message="Failed to load pipeline templates"
                    error={loadError}
                    onRetry={() => void refetchTemplates()}
                  />
                )}
                <MutationErrors of={[addExample]} />
              </>
            )}
          >
            <DataGrid
              data={filteredTemplates}
              columns={columns}
              isLoading={templatesLoading}
              enableGrouping
              grouping={['name']}
              visibilityState={{ name: false }}
              renderGroupRow={(row) => <GroupHeader row={row} />}
              emptyMessage={loadFailed ? undefined : 'No pipeline templates yet.'}
              tableWidthMode="fill-last"
              rowHeight={ROW_HEIGHT}
              rowCursor
              onRowClick={(row) => openDetail(row)}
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
