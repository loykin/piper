import { Link } from '@/lib/router'
import { ExternalLink, RefreshCw, Square, Trash2 } from 'lucide-react'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { IconButton } from '@/components/ui/icon-button'
import StatusBadge from '@/shared/components/StatusBadge'
import { useService, useStopService, useRestartService } from '@/features/serving/hooks'
import { serviceLogsStreamURL, servicePredictURL } from '@/features/serving/api'
import { LogViewer } from '@/features/log-viewer/components/LogViewer'
import { serviceActions } from '@/features/serving/actions'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { useConfirmAction } from '@/shared/hooks/useConfirmAction'
import { errorMessage, fmtDate } from '@/lib/format'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'

export function ServingDetailPanel({ name }: { name: string }) {
  const { close } = useSidePanel()
  const projectId = useProjectId()
  const can = useCan()
  const query = useService(name)
  const service = query.data
  const { mutateAsync: stopService, isPending: stopping } = useStopService()
  const restart = useRestartService()
  const confirmation = useConfirmAction<'stop' | 'delete'>()

  if (!service) return <PanelPlaceholder query={query} noun="service" />
  const actions = serviceActions(service.status)

  function handleConfirm() {
    return confirmation.confirm(async () => {
      await stopService(name)
      // A stopped service leaves the list (it moves to the History tab).
      void close()
    })
  }

  return (
    <>
    <PanelTemplate
      eyebrow="Service"
      title={service.name}
      status={<StatusBadge status={service.status} />}
      actions={
        <div className="flex items-center gap-1">
          {service.status === 'running' && can('ANY /services/predict/{path}') && (
            <a href={servicePredictURL(projectId, service.name)} target="_blank" rel="noreferrer" aria-label="Open"
              className="inline-flex h-7 w-7 items-center justify-center rounded-[min(var(--radius-md),12px)] text-primary hover:bg-muted">
              <ExternalLink size={14} />
            </a>
          )}
          {actions.restart && can('POST /services/{name}/restart') && (
            <IconButton icon={<RefreshCw />} label={actions.restartLabel} disabled={restart.isPending}
              onClick={() => restart.mutate(name)} />
          )}
          {actions.stop && can('DELETE /services/{name}') && (
            <IconButton icon={<Square />} label="Stop" onClick={() => confirmation.requestAction('stop')}
              className="text-destructive hover:bg-destructive/10" />
          )}
          {actions.remove && can('DELETE /services/{name}') && (
            <IconButton icon={<Trash2 />} label="Delete" onClick={() => confirmation.requestAction('delete')}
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
      {service.reason && (
        <PanelTemplate.Section title="Failure Reason">
          <p className="whitespace-pre-wrap break-all rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 font-mono text-[11px] text-muted-foreground">{service.reason}</p>
        </PanelTemplate.Section>
      )}
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Internal Endpoint">{(service.status === 'running' && service.endpoint) || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Artifact">{service.artifact || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Namespace">{service.namespace || 'local'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Source Run">
            {service.run_id ? (
              <Link to={`/projects/${projectId}/runs/${encodeURIComponent(service.run_id)}`} className="text-primary hover:underline">
                {service.run_id.slice(0, 16)}…
              </Link>
            ) : '—'}
          </PanelTemplate.Row>
          {service.pid > 0 && (
            <PanelTemplate.Row label="PID">{service.pid}</PanelTemplate.Row>
          )}
          <PanelTemplate.Row label="Deployed">{fmtDate(service.created_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Updated">{fmtDate(service.updated_at)}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>

      {can('GET /services/{name}/logs/stream') && (
        <PanelTemplate.Section title="Logs">
          <LogViewer streamURL={serviceLogsStreamURL(projectId, service.name)} reloadKey={service.updated_at} />
        </PanelTemplate.Section>
      )}

      <PanelTemplate.Section title="Service YAML">
        <pre className="overflow-x-auto rounded border border-border bg-muted/30 p-2 text-xs leading-6 text-muted-foreground">
          {service.yaml || '(empty)'}
        </pre>
      </PanelTemplate.Section>
    </PanelTemplate>

    <ConfirmDialog
      open={confirmation.open}
      onCancel={confirmation.cancel}
      verb={confirmation.action === 'stop' ? 'Stop' : 'Delete'}
      noun="service"
      description={confirmation.action === 'stop'
        ? `"${name}" will stop serving requests immediately.`
        : `"${name}" will be removed and recorded in History.`}
      error={confirmation.error}
      pending={stopping}
      onConfirm={() => void handleConfirm()}
    />
    </>
  )
}
