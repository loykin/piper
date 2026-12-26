// runs feature — the metrics of one run
import { PanelTemplate } from '@loykin/designkit'
import { useRunMetrics } from '../hooks'
import { groupRunMetrics } from '../metrics'

/** The last value of each metric the run's steps reported; nothing without one. */
export function MetricsPanel({ runId, live }: { runId: string; live: boolean }) {
  const { data } = useRunMetrics(runId, live)
  const rows = Object.entries(groupRunMetrics(data ?? [])).flatMap(([step, values]) =>
    Object.entries(values).map(([key, value]) => ({ step, key, value })))
  if (rows.length === 0) return null

  return (
    <PanelTemplate title="Metrics" className="mb-4 h-auto rounded-lg border border-border">
      <dl className="space-y-2">
        {rows.map(({ step, key, value }) => (
          <PanelTemplate.Row key={`${step}/${key}`} label={`${step}/${key}`}>{value}</PanelTemplate.Row>
        ))}
      </dl>
    </PanelTemplate>
  )
}
