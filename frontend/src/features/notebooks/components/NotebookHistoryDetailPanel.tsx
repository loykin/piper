import { PanelTemplate } from '@loykin/designkit'
import type { NotebookHistory } from '@/features/notebooks/types'
import { HistoryPanel } from '@/shared/components/HistoryPanel'

export function NotebookHistoryDetailPanel({ entry }: { entry: NotebookHistory }) {
  return (
    <HistoryPanel entry={entry} specTitle="Notebook YAML">
      <PanelTemplate.Row label="Image">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.image || '—'}</span>
      </PanelTemplate.Row>
      <PanelTemplate.Row label="Runtime">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.runtime_id || '—'}</span>
      </PanelTemplate.Row>
      <PanelTemplate.Row label="Volume">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.volume_id || '—'}</span>
      </PanelTemplate.Row>
      <PanelTemplate.Row label="Work Dir">
        <span className="break-all font-mono text-xs text-muted-foreground">{entry.work_dir || '—'}</span>
      </PanelTemplate.Row>
    </HistoryPanel>
  )
}
