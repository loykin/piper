import { useMemo, useState } from 'react'
import { metricCatalog, metricDefinitions } from './chart'
import { parameterFields, runLabels, sortByMetric, type MetricSort } from './comparison'
import { useExperimentMetrics, useRuns } from './hooks'
import { groupRunMetrics } from './metrics'
import type { RunMetricValues } from './types'

/** The runs of an experiment with their metrics, as the table and the charts both show them. */
export function useExperimentComparison(experiment: string) {
  const [differencesOnly, setDifferencesOnly] = useState(false)
  const [sort, setSort] = useState<MetricSort | null>(null)

  const runQuery = useRuns({ experiment })
  const runs = useMemo(() => runQuery.data ?? [], [runQuery.data])
  const { data: metrics, failures, pending } = useExperimentMetrics(runs)
  const metricsById = useMemo<Record<string, RunMetricValues>>(() => {
    const m: Record<string, RunMetricValues> = Object.create(null)
    runs.forEach((r, i) => {
      const points = metrics[i]
      if (points) m[r.id] = groupRunMetrics(points)
    })
    return m
  }, [runs, metrics])

  return {
    runQuery,
    failures,
    pending,
    /** In the order of the table. */
    rows: useMemo(() => sort ? sortByMetric(runs, metricsById, sort) : runs, [runs, metricsById, sort]),
    labels: useMemo(() => runLabels(runs), [runs]),
    metricsById,
    /** Declared by the pipelines of the runs, in the order declared, then the others. */
    catalog: useMemo(() => metricCatalog(metricsById, metricDefinitions(runs)), [metricsById, runs]),
    paramCols: useMemo(() => parameterFields(runs, differencesOnly), [runs, differencesOnly]),
    differencesOnly,
    toggleDifferencesOnly: () => setDifferencesOnly(previous => !previous),
    sort,
    toggleSort: (step: string, key: string) => setSort(previous =>
      ({ step, key, order: previous?.step === step && previous.key === key && previous.order === 'desc' ? 'asc' : 'desc' })),
  }
}

export type ExperimentComparison = ReturnType<typeof useExperimentComparison>
