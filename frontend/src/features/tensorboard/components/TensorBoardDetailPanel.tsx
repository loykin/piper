import { Link } from '@/lib/router'
import { ExternalLink, RefreshCw, Trash2 } from 'lucide-react'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { buttonVariants } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import StatusBadge from '@/shared/components/StatusBadge'
import { useDeleteTensorBoard, useRestartTensorBoard, useTensorBoard } from '@/features/tensorboard/hooks'
import { tensorBoardLogsStreamURL, tensorBoardURL } from '@/features/tensorboard/api'
import { deleteDescription, tensorBoardActions } from '@/features/tensorboard/actions'
import { LogViewer } from '@/features/log-viewer/components/LogViewer'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { errorMessage, fmtDate } from '@/lib/format'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'

export function TensorBoardDetailPanel({ name }: { name: string }) {
  const { close } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const query = useTensorBoard(name)
  const tb = query.data
  const { mutateAsync: remove, isPending: deleting } = useDeleteTensorBoard()
  const restart = useRestartTensorBoard()
  const deleteTarget = useDeleteTarget<string>()

  if (!tb) return <PanelPlaceholder query={query} noun="TensorBoard" />
  const actions = tensorBoardActions(tb.status)

  return (
    <>
      <PanelTemplate
        eyebrow="TensorBoard"
        title={tb.name}
        status={<StatusBadge status={tb.status} />}
        actions={
          <div className="flex items-center gap-1">
            {tb.status === 'running' && can('ANY /tensorboards/{name}/proxy/{path}') && (
              <a href={tensorBoardURL(projectId, tb.name)} target="_blank" rel="noreferrer"
                className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                <ExternalLink /> Open
              </a>
            )}
            {actions.restart && can('POST /tensorboards/{name}/restart') && (
              <IconButton icon={<RefreshCw />} label={actions.restartLabel} disabled={restart.isPending}
                onClick={() => restart.mutate(name)} />
            )}
            {can('DELETE /tensorboards/{name}') && (
              <IconButton icon={<Trash2 />} label="Delete" onClick={() => deleteTarget.requestDelete(name)}
                className="text-destructive hover:bg-destructive/10" />
            )}
            <PanelCloseButton />
          </div>
        }
      >
        {restart.isError && (
          <PanelTemplate.Section>
            <p className="text-xs text-destructive">{errorMessage(restart.error)}</p>
          </PanelTemplate.Section>
        )}
        {tb.reason && (
          <PanelTemplate.Section title={tb.status === 'failed' ? 'Failure Reason' : 'Reason'}>
            <p className="whitespace-pre-wrap break-all rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 font-mono text-[11px] text-muted-foreground">{tb.reason}</p>
          </PanelTemplate.Section>
        )}
        <PanelTemplate.Section title="Details">
          <dl className="space-y-2">
            <PanelTemplate.Row label="Run">
              <Link to={`/projects/${projectId}/runs/${encodeURIComponent(tb.run_id)}`} className="text-primary hover:underline">{tb.run_id}</Link>
            </PanelTemplate.Row>
            <PanelTemplate.Row label="Artifact">{tb.artifact}</PanelTemplate.Row>
            <PanelTemplate.Row label="Namespace">{tb.namespace || 'local'}</PanelTemplate.Row>
            <PanelTemplate.Row label="Started">{fmtDate(tb.created_at)}</PanelTemplate.Row>
            <PanelTemplate.Row label="Updated">{fmtDate(tb.updated_at)}</PanelTemplate.Row>
          </dl>
        </PanelTemplate.Section>

        {can('GET /tensorboards/{name}/logs/stream') && (
          <PanelTemplate.Section title="Logs">
            <LogViewer streamURL={tensorBoardLogsStreamURL(projectId, tb.name)} reloadKey={tb.updated_at} />
          </PanelTemplate.Section>
        )}

        <PanelTemplate.Section title="TensorBoard YAML">
          <pre className="overflow-x-auto rounded border border-border bg-muted/30 p-2 text-xs leading-6 text-muted-foreground">{tb.yaml}</pre>
        </PanelTemplate.Section>
      </PanelTemplate>

      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun="TensorBoard"
        description={deleteDescription(name)}
        error={deleteTarget.error}
        pending={deleting}
        onConfirm={() => void deleteTarget.confirm(async target => {
          await remove(target)
          void close()
        })}
      />
    </>
  )
}
