// runs feature — the metrics of one run
import { useRunMetrics } from '../hooks'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { ValuesPanel } from './ValuesPanel'

/** The last value of each metric the run's steps reported. */
export function MetricsPanel({ runId, live }: { runId: string; live: boolean }) {
  const query = useRunMetrics(runId, live)
  if (query.isError) {
    return <QueryErrorNotice message="Failed to load metrics" error={query.error} onRetry={() => void query.refetch()} />
  }
  const values = (query.data ?? []).map(({ step_name, key, value }): [string, string] => [`${step_name}/${key}`, String(value)])
  return <ValuesPanel title="Metrics" values={values} />
}
