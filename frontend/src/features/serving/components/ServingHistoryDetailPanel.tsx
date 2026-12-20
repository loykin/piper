import { PanelTemplate } from '@loykin/designkit'
import type { ServiceHistory } from '@/features/serving/types'
import { HistoryPanel } from '@/shared/components/HistoryPanel'

export function ServingHistoryDetailPanel({ entry }: { entry: ServiceHistory }) {
  return (
    <HistoryPanel entry={entry} specTitle="Service YAML">
      <PanelTemplate.Row label="Artifact">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.artifact || '—'}</span>
      </PanelTemplate.Row>
      <PanelTemplate.Row label="Source Run">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.run_id || '—'}</span>
      </PanelTemplate.Row>
      <PanelTemplate.Row label="Endpoint">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.endpoint || '—'}</span>
      </PanelTemplate.Row>
      <PanelTemplate.Row label="Namespace">{entry.namespace || 'local'}</PanelTemplate.Row>
    </HistoryPanel>
  )
}
