import type { RunMetrics, RunMetricValues } from './types'

export function groupRunMetrics(metrics: RunMetrics): RunMetricValues {
  const grouped: RunMetricValues = Object.create(null)
  for (const metric of metrics) {
    if (typeof metric.value !== 'number' || !Number.isFinite(metric.value)) continue
    grouped[metric.step_name] ??= Object.create(null)
    grouped[metric.step_name][metric.key] = metric.value
  }
  return grouped
}
