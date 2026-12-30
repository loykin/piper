import { useMemo, useState } from 'react'
import { comparisonFields, parameterFields, sortByMetric, type MetricSort } from './comparison'
import { useExperimentMetrics, useRuns } from './hooks'
import { groupRunMetrics } from './metrics'
import type { RunMetricValues } from './types'

/** The runs of an experiment with their metrics, as the table and the charts both show them. */
export function useExperimentComparison(experiment: string) {
  const [differencesOnly, setDifferencesOnly] = useState(false)
  const [sort, setSort] = useState<MetricSort | null>(null)

  const runQuery = useRuns({ experiment })
  const runs = useMemo(() => runQuery.data ?? [], [runQuery.data])
  const metricQueries = useExperimentMetrics(runs)
  const metricsById = useMemo<Record<string, RunMetricValues>>(() => {
    const m: Record<string, RunMetricValues> = Object.create(null)
    runs.forEach((r, i) => {
      const query = metricQueries[i]
      if (query.isSuccess) m[r.id] = groupRunMetrics(query.data)
    })
    return m
  }, [runs, metricQueries])

  return {
    runQuery,
    failures: metricQueries.filter(query => query.isError),
    pending: metricQueries.some(query => query.isPending),
    /** In the order of the table. */
    rows: useMemo(() => sort ? sortByMetric(runs, metricsById, sort) : runs, [runs, metricsById, sort]),
    metricsById,
    metricCols: useMemo(() => comparisonFields(Object.values(metricsById)), [metricsById]),
    paramCols: useMemo(() => parameterFields(runs, differencesOnly), [runs, differencesOnly]),
    differencesOnly,
    toggleDifferencesOnly: () => setDifferencesOnly(previous => !previous),
    sort,
    toggleSort: (step: string, key: string) => setSort(previous =>
      ({ step, key, order: previous?.step === step && previous.key === key && previous.order === 'desc' ? 'asc' : 'desc' })),
  }
}

export type ExperimentComparison = ReturnType<typeof useExperimentComparison>
