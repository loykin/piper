import { PanelTemplate } from '@loykin/designkit'
import { Check, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Link } from '@/lib/router'
import { fmtDate } from '@/lib/format'
import { useAuth } from '@/features/auth/context'
import { actorDisplayName } from '@/features/notebook-executions/actors'
import { useActorNames } from '@/features/notebook-executions/useActorNames'
import { UnknownParams } from '@/features/pipelines/components/UnknownParams'
import { usePipeline } from '@/features/pipelines/hooks'
import { templateParams } from '@/features/pipelines/params'
import { useCan, useProjectRole } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import { CopyableId } from '@/shared/components/CopyableId'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import StatusBadge from '@/shared/components/StatusBadge'
import { hasMutationError } from '@/shared/mutationErrors'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { AgentVersionNotice, VersionYaml } from './AgentVersion'
import { useDecideRunRequest, useRunRequest } from '../hooks'

export function RunRequestDetailPanel({ id }: { id: string }) {
  const can = useCan()
  const role = useProjectRole()
  const { user } = useAuth()
  const base = `/projects/${useProjectId()}`
  const approve = useDecideRunRequest('approve')
  const deny = useDecideRunRequest('deny')
  const cancel = useDecideRunRequest('cancel')
  const query = useRunRequest(id)
  const request = query.data
  const actorNames = useActorNames([request?.requested_by, request?.decided_by])
  const template = usePipeline(request?.template_version_id ?? '')
  if (!request) return <PanelPlaceholder query={query} noun="run request" />

  const canDecide = can('POST /run-requests/{id}/approve')
  // The server lets an admin cancel any request and anyone else only their own.
  const canCancel = !canDecide && can('POST /run-requests/{id}/cancel') && role !== 'admin' && user !== null && request.requested_by === user.id
  const pending = approve.isPending || deny.isPending || cancel.isPending
  const count = request.runs.length
  // An agent guesses names, and a wrong one runs with the template value.
  const params = template.data ? templateParams(template.data.yaml ?? '') : []
  const unknown = template.data
    ? [...new Set(request.runs.flatMap(run => Object.keys(run.params)))].filter(name => !params.some(param => param.name === name))
    : []

  return (
    <PanelTemplate
      eyebrow="Pipeline Run Request"
      title={`${request.template_name} v${request.template_version}`}
      status={<StatusBadge status={request.status} />}
      actions={<PanelCloseButton />}
    >
      <PanelTemplate.Section title={count === 1 ? '1 Run' : `${count} Runs`}>
        <ol className="max-h-96 space-y-2 overflow-y-auto">
          {request.runs.map((run, i) => {
            const params = Object.entries(run.params)
            return (
              <li key={i} className="rounded-md border border-border p-2 text-xs">
                <div className="flex items-baseline justify-between gap-2">
                  <span className="min-w-0 break-all font-medium">{run.name || `Run ${i + 1}`}</span>
                  {request.run_ids[i] && <Link className="shrink-0 text-primary hover:underline" to={`${base}/runs/${encodeURIComponent(request.run_ids[i])}`}>Open Run</Link>}
                </div>
                {params.length === 0
                  ? <p className="mt-1 text-muted-foreground">Template values</p>
                  : <p className="mt-1 whitespace-pre-wrap break-all font-mono text-muted-foreground">{params.map(([key, value]) => `${key} = ${JSON.stringify(value)}`).join('\n')}</p>}
              </li>
            )
          })}
        </ol>
        <UnknownParams params={params} names={unknown} />
        {request.status === 'awaiting_approval' && template.isError && <QueryErrorNotice message="Failed to load the pipeline of this request" error={template.error} onRetry={() => void template.refetch()} />}
        {template.data && <AgentVersionNotice version={template.data} />}
        {request.status === 'awaiting_approval' && (canDecide || canCancel) && (
          <div className="mt-3 space-y-2">
            <div className="flex items-center gap-2">
              {canDecide && <Button size="sm" onClick={() => approve.mutate(id)} disabled={pending}><Check />Approve</Button>}
              {canDecide && <Button size="sm" variant="destructive" onClick={() => deny.mutate(id)} disabled={pending}><X />Deny</Button>}
              {canCancel && <Button size="sm" variant="outline" onClick={() => cancel.mutate(id)} disabled={pending}><X />Cancel Request</Button>}
            </div>
            {canDecide && <p className="text-xs text-muted-foreground">Approving starts exactly these runs of this template version.</p>}
          </div>
        )}
        {hasMutationError([approve, deny, cancel]) && <MutationErrors of={[approve, deny, cancel]} />}
      </PanelTemplate.Section>
      {request.error && (
        <PanelTemplate.Section title="Error">
          <p className="whitespace-pre-wrap text-sm text-destructive">{request.error}</p>
        </PanelTemplate.Section>
      )}
      {template.data && <VersionYaml version={template.data} />}
      <PanelTemplate.Section title="Target">
        <dl className="space-y-2">
          <PanelTemplate.Row label="ID"><CopyableId id={request.id} /></PanelTemplate.Row>
          <PanelTemplate.Row label="Pipeline"><Link className="text-primary hover:underline" to={`${base}/pipelines?name=${encodeURIComponent(request.template_name)}`}>{request.template_name} v{request.template_version}</Link></PanelTemplate.Row>
          <PanelTemplate.Row label="Experiment">{request.experiment
            ? <Link className="text-primary hover:underline" to={`${base}/experiments/${encodeURIComponent(request.experiment)}/compare`}>{request.experiment}</Link>
            : '—'}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
      <PanelTemplate.Section title="Audit">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Requested by">{actorDisplayName(actorNames, request.requested_by)} · {fmtDate(request.created_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Source">{request.client_id || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Decided by">{request.decided_at ? `${actorDisplayName(actorNames, request.decided_by)} · ${fmtDate(request.decided_at)}` : '—'}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
