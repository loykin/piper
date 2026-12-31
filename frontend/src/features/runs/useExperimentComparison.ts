import { useMemo, useState } from 'react'
import { metricCatalog, metricDefinitions } from './chart'
import { parameterFields, runLabels, sortByMetric, type MetricSort } from './comparison'
import { useExperimentMetrics, useExperimentRuns } from './hooks'
import { groupRunMetrics } from './metrics'
import type { RunMetric, RunMetricValues } from './types'

/** The runs of an experiment with their metrics, as the table and the charts both show them. */
export function useExperimentComparison(experiment: string) {
  const [differencesOnly, setDifferencesOnly] = useState(false)
  const [sort, setSort] = useState<MetricSort | null>(null)

  const runQuery = useExperimentRuns(experiment)
  const runs = useMemo(() => runQuery.data?.items ?? [], [runQuery.data])
  const metricQuery = useExperimentMetrics(experiment, runs)
  const metrics = metricQuery.data?.items
  // The metrics shown are those of before while the ones of a new run are read.
  const waiting = metricQuery.isPending || metricQuery.isPlaceholderData
  const metricsById = useMemo<Record<string, RunMetricValues>>(() => {
    const byRun = new Map<string, RunMetric[]>()
    for (const point of metrics ?? []) byRun.set(point.run_id, [...byRun.get(point.run_id) ?? [], point])
    const m: Record<string, RunMetricValues> = Object.create(null)
    for (const { id } of metrics ? runs : []) {
      const points = byRun.get(id)
      // A run that was read and has none is not one still to be read.
      if (points || !waiting) m[id] = groupRunMetrics(points ?? [])
    }
    return m
  }, [runs, metrics, waiting])

  return {
    runQuery,
    metricQuery,
    /** Whether the metrics of the runs are still to be read. */
    pending: runs.length > 0 && waiting,
    /** Runs of the experiment that are not compared. */
    left: (runQuery.data?.total ?? 0) - runs.length,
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
