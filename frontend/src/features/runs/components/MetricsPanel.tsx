// runs feature — the metrics of one run
import { useMemo } from 'react'
import { fmtField, metricCatalog } from '../chart'
import { useRunMetrics } from '../hooks'
import { groupRunMetrics } from '../metrics'
import type { MetricDefinition } from '../types'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { ValuesPanel } from './ValuesPanel'

/** The last value of each metric the run's steps reported. */
export function MetricsPanel({ runId, live, definitions }: { runId: string; live: boolean; definitions?: MetricDefinition[] }) {
  const query = useRunMetrics(runId, live)
  const values = useMemo(() => {
    const run = { id: runId }
    return metricCatalog({ [runId]: groupRunMetrics(query.data ?? []) }, definitions).metrics
      .map((field): [string, string, string] => [
        field.label, fmtField(field, field.valueOf(run)!, 15), [`${field.step}/${field.key}`, field.description].filter(Boolean).join(': '),
      ])
  }, [query.data, runId, definitions])
  if (query.isError) {
    return <QueryErrorNotice message="Failed to load metrics" error={query.error} onRetry={() => void query.refetch()} />
  }
  return <ValuesPanel title="Metrics" values={values} />
}
