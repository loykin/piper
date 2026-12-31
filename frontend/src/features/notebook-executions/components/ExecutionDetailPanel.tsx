import { Button } from '@/components/ui/button'
import { PanelTemplate } from '@loykin/designkit'
import { Check, Square, X } from 'lucide-react'
import StatusBadge from '@/shared/components/StatusBadge'
import { useApproveExecution, useCancelExecution, useDenyExecution, useExecution, useExecutionCells } from '../hooks'
import { fmtDate } from '@/lib/format'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { ExecutionCells } from './ExecutionCells'
import { CopyableId } from '@/shared/components/CopyableId'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { hasMutationError } from '@/shared/mutationErrors'
import { useConfirmAction } from '@/shared/hooks/useConfirmAction'
import { actorDisplayName } from '../actors'
import { useActorNames } from '../useActorNames'
import { useAuth } from '@/features/auth/context'
import { useCan, useProjectRole } from '@/features/projects/access'

function date(value?: string) {
  return value ? fmtDate(value) : '—'
}

export function ExecutionDetailPanel({ id }: { id: string }) {
  const can = useCan()
  const role = useProjectRole()
  const { user } = useAuth()
  const approve = useApproveExecution()
  const deny = useDenyExecution()
  const cancel = useCancelExecution()
  const cancelConfirmation = useConfirmAction<'cancel'>()
  // Polls while the execution is still running — see useExecution.
  const query = useExecution(id)
  const execution = query.data
  const actorNames = useActorNames([execution?.requested_by, execution?.approved_by, execution?.denied_by])
  const awaiting = execution?.status === 'awaiting_approval'
  const cells = useExecutionCells(id, execution?.status)
  if (!execution) return <PanelPlaceholder query={query} noun="execution" />
  const requestedBy = actorDisplayName(actorNames, execution.requested_by)
  const approvedBy = actorDisplayName(actorNames, execution.approved_by)
  const deniedBy = actorDisplayName(actorNames, execution.denied_by)
  const active = ['queued', 'running'].includes(execution.status)
  // The server lets an admin cancel any execution and anyone else only their own.
  const canCancel = can('POST /notebook-executions/{id}/cancel')
    && (role === 'admin' || (user !== null && execution.requested_by === user.id))

  return (
    <>
    <PanelTemplate
      eyebrow="Notebook Execution"
      title={execution.notebook_path || execution.notebook_name}
      status={<StatusBadge status={execution.status} />}
      actions={<div className="flex items-center gap-1">
        {active && canCancel && <Button size="sm" variant="outline" onClick={() => cancelConfirmation.requestAction('cancel')}><Square />Cancel</Button>}
        <PanelCloseButton />
      </div>}
    >
      <PanelTemplate.Section title="Cells">
        <ExecutionCells query={cells} />
        {awaiting && (can('POST /notebook-executions/{id}/approve') || can('POST /notebook-executions/{id}/deny')) && (
          <div className="mt-3 space-y-2">
            <div className="flex items-center gap-2">
              {can('POST /notebook-executions/{id}/approve') && (
                <Button size="sm" onClick={() => approve.mutate(execution)} disabled={!cells.data || approve.isPending}><Check />Approve</Button>
              )}
              {can('POST /notebook-executions/{id}/deny') && (
                <Button size="sm" variant="destructive" onClick={() => deny.mutate(execution)} disabled={deny.isPending}><X />Deny</Button>
              )}
            </div>
            <p className="text-xs text-muted-foreground">
              Approving runs exactly this code. If it changes before the run starts, nothing runs.
            </p>
            {hasMutationError([approve, deny]) && <MutationErrors of={[approve, deny]} />}
          </div>
        )}
      </PanelTemplate.Section>
      <PanelTemplate.Section title="Target">
        <dl className="space-y-2">
          <PanelTemplate.Row label="ID"><CopyableId id={execution.id} /></PanelTemplate.Row>
          <PanelTemplate.Row label="Notebook">{execution.notebook_name}</PanelTemplate.Row>
          <PanelTemplate.Row label="Path"><span className="break-all font-mono text-xs">{execution.notebook_path}</span></PanelTemplate.Row>
          <PanelTemplate.Row label="Result"><span className="break-all font-mono text-xs">{execution.result_path || '—'}</span></PanelTemplate.Row>
          <PanelTemplate.Row label="Kind">{execution.kind}</PanelTemplate.Row>
          <PanelTemplate.Row label="Progress">{execution.current_cell} / {execution.total_cells}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
      <PanelTemplate.Section title="Audit">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Requested by">{requestedBy}</PanelTemplate.Row>
          <PanelTemplate.Row label="Source">{execution.client_id || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Queued">{date(execution.queued_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Started">{date(execution.started_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Finished">{date(execution.finished_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Approved by">{execution.approved_by ? approvedBy : '—'} {execution.approved_at ? `· ${date(execution.approved_at)}` : ''}</PanelTemplate.Row>
          <PanelTemplate.Row label="Denied by">{execution.denied_by ? deniedBy : '—'} {execution.denied_at ? `· ${date(execution.denied_at)}` : ''}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
      {(execution.error_code || execution.error_message) && <PanelTemplate.Section title="Error">
        <p className="text-sm text-destructive">{execution.error_code || 'execution_error'}</p>
        <p className="mt-1 whitespace-pre-wrap text-xs text-muted-foreground">{execution.error_message}</p>
      </PanelTemplate.Section>}
    </PanelTemplate>
    <ConfirmDialog
      open={cancelConfirmation.open}
      onCancel={cancelConfirmation.cancel}
      verb="Cancel"
      noun="execution"
      description={`Execution ${execution.id} of "${execution.notebook_name}" will be stopped.`}
      error={cancelConfirmation.error}
      pending={cancel.isPending}
      onConfirm={() => void cancelConfirmation.confirm(async () => { await cancel.mutateAsync(execution) })}
    />
    </>
  )
}
