// runs feature — the metrics of one run
import { useRunMetrics } from '../hooks'
import { groupRunMetrics } from '../metrics'
import { ValuesPanel } from './ValuesPanel'

/** The last value of each metric the run's steps reported. */
export function MetricsPanel({ runId, live }: { runId: string; live: boolean }) {
  const { data } = useRunMetrics(runId, live)
  const values = Object.entries(groupRunMetrics(data ?? [])).flatMap(([step, metrics]) =>
    Object.entries(metrics).map(([key, value]): [string, string] => [`${step}/${key}`, String(value)]))
  return <ValuesPanel title="Metrics" values={values} />
}
