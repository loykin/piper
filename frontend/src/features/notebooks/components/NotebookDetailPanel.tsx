import { ExternalLink, RefreshCw, Workflow, Square, Trash2 } from 'lucide-react'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { buttonVariants } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import StatusBadge from '@/shared/components/StatusBadge'
import { YamlMirror } from '@/components/ui/yaml-mirror'
import { useNotebook, useStopNotebook, useStartNotebook } from '@/features/notebooks/hooks'
import { notebookLogsStreamURL, notebookProxyURL } from '@/features/notebooks/api'
import { LogViewer } from '@/features/log-viewer/components/LogViewer'
import { useCan } from '@/features/projects/access'
import { Link, useNavigate } from '@/lib/router'
import { fmtDate } from '@/lib/format'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { DeleteNotebookDialog } from './DeleteNotebookDialog'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { hasMutationError } from '@/shared/mutationErrors'

export function NotebookDetailPanel({ name, projectId }: { name: string; projectId: string }) {
  const { close } = useSidePanel()
  const can = useCan()
  const navigate = useNavigate()
  const query = useNotebook(name)
  const notebook = query.data
  const stopMutation = useStopNotebook()
  const startMutation = useStartNotebook()
  const stopping = stopMutation.isPending
  const starting = startMutation.isPending
  const deleteTarget = useDeleteTarget<string>()

  const busy = stopping || starting

  /** The editor of a new template that runs from this notebook's files. */
  function createTemplate(volume: string) {
    const source = new URLSearchParams({ source: 'notebook-volume', volume, name })
    void navigate(`/projects/${projectId}/pipelines/editor?${source.toString()}`)
  }

  if (!notebook) return <PanelPlaceholder query={query} noun="notebook" />

  return (
    <>
    <PanelTemplate
      eyebrow="Notebook Server"
      title={notebook.name}
      status={<StatusBadge status={notebook.status} />}
      actions={
        <div className="flex items-center gap-1">
          {notebook.status === 'running' && can('ANY /notebooks/{name}/proxy/{path}') && (
            <a href={notebookProxyURL(projectId, notebook.name)} target="_blank" rel="noreferrer"
              className={buttonVariants({ variant: 'outline', size: 'sm' })}>
              <ExternalLink /> Open
            </a>
          )}
          {notebook.volume_id && can('POST /pipeline-templates') && (
            <IconButton icon={<Workflow />} label="New Template"
              onClick={() => createTemplate(notebook.volume_id!)} />
          )}
          {notebook.status === 'running' && can('POST /notebooks/{name}/stop') && (
            <IconButton icon={<Square />} label="Stop" disabled={busy}
              onClick={() => stopMutation.mutate(name)}
              className="text-destructive hover:bg-destructive/10" />
          )}
          {(notebook.status === 'stopped' || notebook.status === 'failed') && can('POST /notebooks/{name}/start') && (
            <IconButton icon={<RefreshCw />} label="Start" disabled={busy}
              onClick={() => startMutation.mutate(name)} />
          )}
          {can('DELETE /notebooks/{name}') && (
            <IconButton icon={<Trash2 />} label="Delete" disabled={busy}
              onClick={() => deleteTarget.requestDelete(name)}
              className="text-muted-foreground hover:text-destructive" />
          )}
          <PanelCloseButton />
        </div>
      }
    >
      {hasMutationError([stopMutation, startMutation]) && (
        <PanelTemplate.Section>
          <MutationErrors of={[stopMutation, startMutation]} />
        </PanelTemplate.Section>
      )}
      {notebook.reason && (
        <PanelTemplate.Section title={notebook.status === 'failed' ? 'Failure Reason' : 'Reason'}>
          <p className="whitespace-pre-wrap break-all rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 font-mono text-[11px] text-muted-foreground">{notebook.reason}</p>
        </PanelTemplate.Section>
      )}
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Environment">{notebook.env || notebook.image || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Work Dir">{notebook.work_dir || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Volume">{notebook.volume_id || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Internal Endpoint">{(notebook.status === 'running' && notebook.endpoint) || '—'}</PanelTemplate.Row>
          <PanelTemplate.Row label="Created">{fmtDate(notebook.created_at)}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>

      <PanelTemplate.Section title="Agent Executions">
        <Link
          to={`/projects/${projectId}/agents?notebook=${encodeURIComponent(notebook.name)}`}
          className="text-sm text-primary hover:underline"
        >
          View AI agent executions and approvals
        </Link>
      </PanelTemplate.Section>

      {can('GET /notebooks/{name}/logs/stream') && (
        <PanelTemplate.Section title="Logs">
          <LogViewer streamURL={notebookLogsStreamURL(projectId, notebook.name)} reloadKey={notebook.updated_at} />
        </PanelTemplate.Section>
      )}

      <PanelTemplate.Section title="Notebook YAML">
        <YamlMirror value={notebook.yaml || ''} readOnly className="min-h-[14rem]" />
      </PanelTemplate.Section>
    </PanelTemplate>

    <DeleteNotebookDialog target={deleteTarget} onDeleted={() => void close()} />
    </>
  )
}
