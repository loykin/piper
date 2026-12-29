import { useState } from 'react'
import { ExternalLink, RefreshCw, Search, Trash2 } from 'lucide-react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { IconButton } from '@/components/ui/icon-button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { FilterInput } from '@loykin/filter-input'
import { useDeleteTensorBoard, useRestartTensorBoard, useTensorBoardsPaged } from '@/features/tensorboard/hooks'
import { TensorBoardDetailPanel } from '@/features/tensorboard/components/TensorBoardDetailPanel'
import { tensorBoardColumns } from '@/features/tensorboard/columns'
import { deleteDescription, tensorBoardActions } from '@/features/tensorboard/actions'
import { tensorBoardURL } from '@/features/tensorboard/api'
import type { TensorBoard } from '@/features/tensorboard/types'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { RowActions } from '@/shared/components/RowActions'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useTextFilter } from '@/shared/hooks/useTextFilter'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'

const PAGE_SIZE = 20

function TensorBoardPageInner() {
  const { open, close } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const [pageIndex, setPageIndex] = useState(0)
  const query = useTensorBoardsPaged(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const total = query.data?.total ?? 0
  const { mutateAsync: remove, isPending: deleting } = useDeleteTensorBoard()
  const restart = useRestartTensorBoard()
  const deleteTarget = useDeleteTarget<TensorBoard>()
  const [nameFilter, setNameFilter] = useState('')
  // Filters only the current page, as the Serving list does.
  const rows = useTextFilter(query.data?.items, nameFilter, tb => tb.name)

  const actionColumn: DataGridColumnDef<TensorBoard> = {
    id: 'actions',
    header: '',
    meta: { minWidth: 100 },
    cell: ({ row }) => {
      const tb = row.original
      const actions = tensorBoardActions(tb.status)
      return (
        <RowActions className="justify-start">
          {tb.status === 'running' && can('ANY /tensorboards/{name}/proxy/{path}') && (
            <Tooltip>
              <TooltipTrigger>
                <a
                  href={tensorBoardURL(projectId, tb.name)}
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
          {actions.restart && can('POST /tensorboards/{name}/restart') && (
            <IconButton icon={<RefreshCw />} label={actions.restartLabel}
              onClick={e => { e.stopPropagation(); restart.mutate(tb.name) }} />
          )}
          {can('DELETE /tensorboards/{name}') && (
            <IconButton icon={<Trash2 />} label="Delete"
              onClick={e => { e.stopPropagation(); deleteTarget.requestDelete(tb) }}
              className="text-destructive hover:bg-destructive/10" />
          )}
        </RowActions>
      )
    },
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs />} />}
      title="TensorBoard"
      description="Looks at the event files a training stored. Each one runs until you delete it."
    >
      <DataBodyTemplate.Resource
        toolbarLeft={
          <div className="w-48">
            <FilterInput
              config={{
                key: 'tensorBoardSearch',
                type: 'text',
                placeholder: 'Search by name…',
                display: { size: 'sm', leadingIcon: <Search /> },
              }}
              value={nameFilter}
              onChange={v => setNameFilter(typeof v === 'string' ? v : '')}
            />
          </div>
        }
        toolbarRight={can('POST /tensorboards') && <CreateButton verb="Start" noun="TensorBoard" to={`/projects/${projectId}/tensorboards/new`} />}
        notice={(query.isError || restart.isError) && (
          <>
            {query.isError && (
              <QueryErrorNotice message="Failed to load the list" error={query.error} onRetry={() => void query.refetch()} />
            )}
            <MutationErrors of={[restart]} />
          </>
        )}
      >
        <DataGrid
          data={rows}
          columns={[...tensorBoardColumns, actionColumn]}
          emptyContent={!query.isError && (
            <div className="py-12 text-center">
              <p className="text-sm text-muted-foreground">No TensorBoard is running.</p>
              <p className="mt-1 text-xs text-muted-foreground/60">
                Open a run whose artifact holds event files and choose TensorBoard.
              </p>
            </div>
          )}
          tableWidthMode="fill-last"
          rowHeight={48}
          rowCursor
          onRowClick={row => open(<TensorBoardDetailPanel name={row.name} />, { size: 520 })}
          classNames={{ footer: 'pt-3' }}
          pagination={{
            pageSize: PAGE_SIZE,
            pageIndex,
            pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)),
            onPageChange: setPageIndex,
          }}
          footer={table => <DataGridPaginationBar table={table} totalCount={total} />}
        />
      </DataBodyTemplate.Resource>
      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun="TensorBoard"
        description={deleteDescription(deleteTarget.target?.name ?? '')}
        error={deleteTarget.error}
        pending={deleting}
        onConfirm={() => void deleteTarget.confirm(async tb => {
          await remove(tb.name)
          void close()
        })}
      />
    </DataBodyTemplate>
  )
}

export default function TensorBoardPage() {
  return (
    <SidePanelProvider defaultSize={520} defaultMinSize={380} defaultMaxSize={900}>
      <TensorBoardPageInner />
    </SidePanelProvider>
  )
}
