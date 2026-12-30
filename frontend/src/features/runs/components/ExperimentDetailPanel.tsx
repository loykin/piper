import { useMemo, useState } from 'react'
import { ArrowUpDown } from 'lucide-react'
import { DataGrid, type DataGridColumnDef } from '@loykin/gridkit'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { Button } from '@/components/ui/button'
import StatusBadge from '@/shared/components/StatusBadge'
import { useRuns, useExperimentMetrics } from '@/features/runs/hooks'
import { groupRunMetrics } from '@/features/runs/metrics'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { comparisonFields, metricDelta, parameterCell, parameterFields, sortByMetric, type MetricSort } from '../comparison'
import type { Run, RunMetricValues } from '@/features/runs/types'
import { RunDetailPanel } from './RunDetailPanel'
import { fmtDate } from '@/lib/format'
import { PanelCloseButton } from '@/shared/components/PanelPlaceholder'

export function ExperimentDetailPanel({ experiment }: { experiment: string }) {
  const { open } = useSidePanel()
  const [differencesOnly, setDifferencesOnly] = useState(false)
  const [baselineId, setBaselineId] = useState<string>()
  const [sort, setSort] = useState<MetricSort | null>(null)

  const runQuery = useRuns({ experiment })
  const runs = useMemo(() => runQuery.data ?? [], [runQuery.data])
  const metricQueries = useExperimentMetrics(runs)
  const failures = metricQueries.filter(query => query.isError)
  const metricsById = useMemo<Record<string, RunMetricValues>>(() => {
    const m: Record<string, RunMetricValues> = Object.create(null)
    runs.forEach((r, i) => {
      const query = metricQueries[i]
      if (query.isSuccess) m[r.id] = groupRunMetrics(query.data)
    })
    return m
  }, [runs, metricQueries])

  const pending = metricQueries.some(query => query.isPending)
  const rows = sort ? sortByMetric(runs, metricsById, sort) : runs
  const paramCols = useMemo(() => parameterFields(runs, differencesOnly), [runs, differencesOnly])
  const metricCols = useMemo(() => comparisonFields(Object.values(metricsById)), [metricsById])

  const columns = useMemo<DataGridColumnDef<Run>[]>(() => {
    const cols: DataGridColumnDef<Run>[] = [
      {
        id: 'run', header: 'Baseline', meta: { minWidth: 112 },
        cell: ({ row: { original: run } }) => (
          <Button
            size="sm"
            variant={baselineId === run.id ? 'default' : 'outline'}
            aria-label={`Baseline ${run.id}`}
            aria-pressed={baselineId === run.id}
            title={run.id}
            onClick={event => {
              event.stopPropagation()
              setBaselineId(previous => previous === run.id ? undefined : run.id)
            }}
          >
            {run.id.slice(-8)}
          </Button>
        ),
      },
      {
        id: 'status', header: 'Status', meta: { minWidth: 100 },
        cell: ({ row }) => <StatusBadge status={row.original.status} />,
      },
    ]
    for (const { id, step, key } of metricCols) {
      const isSorted = sort?.step === step && sort?.key === key
      cols.push({
        id: `metric_${id}`,
        header: () => (
          <Button
            variant="ghost"
            size="sm"
            className={`-ml-1 h-7 gap-1 text-xs font-medium ${isSorted ? 'text-primary' : ''}`}
            onClick={() => setSort(prev =>
              prev?.step === step && prev?.key === key
                ? { step, key, order: prev.order === 'desc' ? 'asc' : 'desc' }
                : { step, key, order: 'desc' }
            )}
          >
            {step}/{key}
            <ArrowUpDown className="h-3 w-3" />
            {isSorted && <span className="text-[10px]">{sort!.order}</span>}
          </Button>
        ),
        meta: { minWidth: 110 },
        cell: ({ row }) => {
          const metrics = metricsById[row.original.id]
          if (!metrics) return <span>{pending ? 'Loading…' : 'Unavailable'}</span>
          const v = metrics[step]?.[key]
          const delta = baselineId && baselineId !== row.original.id
            ? metricDelta(v, metricsById[baselineId]?.[step]?.[key])
            : undefined
          return (
            <div className="font-mono text-xs">
              <span>{v ?? '—'}</span>
              {delta !== undefined && <div className="text-muted-foreground">Δ {delta}</div>}
            </div>
          )
        },
      })
    }
    for (const field of paramCols) {
      cols.push({
        id: `param_${field.id}`,
        header: `${field.step}/${field.key}`,
        meta: { minWidth: 110 },
        cell: ({ row }) => {
          if (!row.original.step_inputs) return <span>Unavailable</span>
          const { text, original, changed } = parameterCell(row.original, field)
          return (
            <span
              className={`truncate font-mono text-xs ${changed ? 'font-medium text-primary' : ''}`}
              title={changed ? `${text} (default: ${original ?? 'none'})` : text}
            >
              {text ?? '—'}
            </span>
          )
        },
      })
    }
    cols.push({
      id: 'started_at', header: 'Started', meta: { minWidth: 130 },
      cell: ({ row }) => (
        <span className="text-xs text-muted-foreground">
          {fmtDate(row.original.started_at)}
        </span>
      ),
    })
    return cols
  }, [paramCols, metricCols, metricsById, sort, baselineId, pending])

  return (
    <PanelTemplate
      eyebrow="Experiment"
      title={experiment}
      actions={
        <>
          <Button size="sm" variant={differencesOnly ? 'default' : 'outline'}
            aria-pressed={differencesOnly} onClick={() => setDifferencesOnly(previous => !previous)}>
            Differences Only
          </Button>
          <PanelCloseButton />
        </>
      }
      footer={
        <p className="text-xs text-muted-foreground">
          {runs.length} run{runs.length !== 1 ? 's' : ''} · Select a run ID to compare metrics. Highlighted inputs differ from defaults.
        </p>
      }
    >
      <PanelTemplate.Section>
        {runQuery.isError && (
          <QueryErrorNotice message="Failed to load runs" error={runQuery.error} onRetry={() => void runQuery.refetch()} />
        )}
        {failures.length > 0 && (
          <QueryErrorNotice
            message="Failed to load some run metrics"
            error={failures[0].error}
            onRetry={() => failures.forEach(query => void query.refetch())}
          />
        )}
        {runs.some(run => !run.step_inputs) && (
          <p className="text-sm text-muted-foreground">Some run inputs are unavailable and excluded from parameter comparisons.</p>
        )}
        <DataGrid
          data={rows}
          columns={columns}
          emptyMessage={runQuery.isSuccess ? 'No runs in this experiment.' : undefined}
          tableWidthMode="fill-last"
          rowHeight={44}
          rowCursor
          onRowClick={(row) => open(<RunDetailPanel id={row.id} />, { size: 480 })}
        />
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
