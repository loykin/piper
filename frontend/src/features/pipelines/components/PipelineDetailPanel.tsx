import { CalendarClock, CopyPlus, Play, Trash2 } from 'lucide-react'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { IconButton } from '@/components/ui/icon-button'
import { Badge } from '@/components/ui/badge'
import { YamlMirror } from '@/components/ui/yaml-mirror'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { usePipeline } from '../hooks'
import type { PipelineTemplate } from '../types'
import { fmtDate } from '@/lib/format'
import { useCan } from '@/features/projects/access'
import { actorDisplayName } from '@/features/notebook-executions/actors'
import { useActorNames } from '@/features/notebook-executions/useActorNames'

interface Props {
  id: string
  onRun: (t: PipelineTemplate) => void
  onDeploy: (t: PipelineTemplate) => void
  onNewVersion: (t: PipelineTemplate) => void
  onDelete: (t: PipelineTemplate) => void
}

export function PipelineDetailPanel({ id, onRun, onDeploy, onNewVersion, onDelete }: Props) {
  const { close } = useSidePanel()
  const can = useCan()
  const query = usePipeline(id)
  const t = query.data
  const actorNames = useActorNames([t?.created_by])
  if (!t) return <PanelPlaceholder query={query} noun="pipeline template" />

  return (
    <PanelTemplate
      eyebrow={`v${t.version}`}
      title={t.name}
      actions={
        <div className="flex items-center gap-1">
          {can('POST /pipeline-templates/{id}/run') && (
            <IconButton icon={<Play />} label="Run" onClick={() => { onRun(t); void close() }} />
          )}
          {can('POST /pipeline-templates/{id}/deploy') && (
            <IconButton icon={<CalendarClock />} label="Deploy to Schedule" onClick={() => { onDeploy(t); void close() }} />
          )}
          {can('POST /pipeline-templates') && (
            <IconButton icon={<CopyPlus />} label={`New version from v${t.version}`} onClick={() => { onNewVersion(t); void close() }} />
          )}
          {can('DELETE /pipeline-templates/{id}') && (
            <IconButton
              icon={<Trash2 />} label="Delete"
              onClick={() => onDelete(t)}
              className="text-destructive hover:bg-destructive/10"
            />
          )}
          <PanelCloseButton />
        </div>
      }
    >
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Version">v{t.version}</PanelTemplate.Row>
          <PanelTemplate.Row label="Submitted">{fmtDate(t.created_at)}</PanelTemplate.Row>
          {(t.created_by || t.client_id) && (
            <PanelTemplate.Row label="Saved by">{t.client_id ? `Agent ${t.client_id}${t.created_by ? ` for ${actorDisplayName(actorNames, t.created_by)}` : ''}` : actorDisplayName(actorNames, t.created_by)}</PanelTemplate.Row>
          )}
          {t.volume_id && (
            <PanelTemplate.Row label="Volume">{t.volume_id}</PanelTemplate.Row>
          )}
          <PanelTemplate.Row label="Version ID">{t.id}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>

      {t.description && (
        <PanelTemplate.Section title="Description">
          <p className="text-sm text-muted-foreground">{t.description}</p>
        </PanelTemplate.Section>
      )}

      {t.tags && t.tags.length > 0 && (
        <PanelTemplate.Section title="Tags">
          <div className="flex flex-wrap gap-1.5">
            {t.tags.map(tag => (
              <Badge key={tag} variant="secondary">{tag}</Badge>
            ))}
          </div>
        </PanelTemplate.Section>
      )}

      <PanelTemplate.Section title="Pipeline YAML">
        <YamlMirror value={t.yaml ?? ''} readOnly />
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
