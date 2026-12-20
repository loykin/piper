import type { ReactNode } from 'react'
import { PanelTemplate } from '@loykin/designkit'
import StatusBadge from '@/shared/components/StatusBadge'
import { PanelCloseButton } from '@/shared/components/PanelPlaceholder'
import type { HistoryEntry } from '@/shared/history'
import { fmtDate, fmtDuration } from '@/lib/format'

/**
 * The detail panel of a history entry: the common fields of every history,
 * with the workload's own rows (`children`) first and its spec last. An entry
 * is immutable, so the panel shows the row it was opened with.
 */
export function HistoryPanel({ entry, specTitle, children }: {
  entry: HistoryEntry
  /** Title of the spec section, e.g. "Notebook YAML". */
  specTitle: string
  children?: ReactNode
}) {
  const failed = entry.status === 'failed'
  return (
    <PanelTemplate
      eyebrow="History"
      title={entry.name}
      status={<StatusBadge status={entry.status} />}
      actions={<PanelCloseButton />}
    >
      {entry.reason && (
        <PanelTemplate.Section title={failed ? 'Failure Reason' : 'Reason'}>
          <p className={`whitespace-pre-wrap break-all rounded-md border px-3 py-2 font-mono text-[11px] text-muted-foreground ${failed ? 'border-destructive/40 bg-destructive/10' : 'border-border bg-muted/30'}`}>
            {entry.reason}
          </p>
        </PanelTemplate.Section>
      )}
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          {children}
          <PanelTemplate.Row label="Started">{fmtDate(entry.started_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Ended">{fmtDate(entry.ended_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Duration">{fmtDuration(entry.started_at, entry.ended_at)}</PanelTemplate.Row>
        </dl>
      </PanelTemplate.Section>
      <PanelTemplate.Section title={specTitle}>
        <pre className="overflow-x-auto rounded border border-border bg-muted/30 p-2 text-xs leading-6 text-muted-foreground">
          {entry.yaml || '(empty)'}
        </pre>
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
