import { ExternalLink, RefreshCw, Trash2 } from 'lucide-react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { IconButton } from '@/components/ui/icon-button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { useDeleteTensorBoard, useRestartTensorBoard, useTensorBoards } from '@/features/tensorboard/hooks'
import { TensorBoardDetailPanel } from '@/features/tensorboard/components/TensorBoardDetailPanel'
import { tensorBoardColumns } from '@/features/tensorboard/columns'
import { deleteDescription, tensorBoardActions } from '@/features/tensorboard/actions'
import { tensorBoardURL } from '@/features/tensorboard/api'
import type { TensorBoard } from '@/features/tensorboard/types'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { RowActions } from '@/shared/components/RowActions'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { EmptyList, ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function TensorBoardPageInner() {
  const { open, close } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const list = useListState()
  const query = useTensorBoards(list.query)
  const { mutateAsync: remove, isPending: deleting } = useDeleteTensorBoard()
  const restart = useRestartTensorBoard()
  const deleteTarget = useDeleteTarget<TensorBoard>()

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
      <ResourceList
        list={list}
        query={query}
        columns={[...tensorBoardColumns, actionColumn]}
        sorts={['name', 'status', 'run_id', 'artifact', 'updated_at']}
        noun="TensorBoards"
        toolbarRight={can('POST /tensorboards') && <CreateButton verb="Start" noun="TensorBoard" to={`/projects/${projectId}/tensorboards/new`} />}
        mutations={[restart]}
        empty={<EmptyList title="No TensorBoard is running.">Open a run whose artifact holds event files and choose TensorBoard.</EmptyList>}
        rowHeight={48}
        onRowClick={row => open(<TensorBoardDetailPanel name={row.name} />, { size: 520 })}
      />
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
