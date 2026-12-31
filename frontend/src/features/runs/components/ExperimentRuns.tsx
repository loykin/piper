import { ArrowUpDown } from 'lucide-react'
import { DataGrid, type DataGridColumnDef } from '@loykin/gridkit'
import { Button } from '@/components/ui/button'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import StatusBadge from '@/shared/components/StatusBadge'
import { fmtDate } from '@/lib/format'
import { fieldDelta, fmtField } from '../chart'
import { parameterCell } from '../comparison'
import type { Run } from '../types'
import { KeepButton } from './RunKeep'
import type { ExperimentComparison } from '../useExperimentComparison'
import { useProjectId } from '@/features/projects/context'
import { Link } from '@/lib/router'

/** What could not be read of an experiment, or nothing. */
export function ExperimentNotices({ comparison: { runQuery, metricQuery, rows, left } }: { comparison: ExperimentComparison }) {
  const projectId = useProjectId()
  return (
    <>
      {runQuery.isError && (
        <QueryErrorNotice message="Failed to load runs" error={runQuery.error} onRetry={() => void runQuery.refetch()} />
      )}
      {metricQuery.isError && (
        <QueryErrorNotice
          message="Failed to load the run metrics"
          error={metricQuery.error}
          onRetry={() => void metricQuery.refetch()}
        />
      )}
      {left > 0 && (
        <p role="status" className="text-sm text-muted-foreground">
          The {rows.length} newest runs are compared. {left} older {left === 1 ? 'run is' : 'runs are'} in the <Link className="text-primary hover:underline" to={`/projects/${projectId}/runs`}>list of runs</Link>.
        </p>
      )}
      {rows.some(run => !run.step_inputs) && (
        <p className="text-sm text-muted-foreground">Some run inputs are unavailable and excluded from parameter comparisons.</p>
      )}
    </>
  )
}

export function DifferencesOnlyButton({ comparison }: { comparison: ExperimentComparison }) {
  return (
    <Button size="sm" variant={comparison.differencesOnly ? 'default' : 'outline'}
      aria-pressed={comparison.differencesOnly} onClick={comparison.toggleDifferencesOnly}>
      Differences Only
    </Button>
  )
}

/** The runs of an experiment, one per row: metrics first, then the parameters. */
export function ExperimentRuns({ comparison, baselineId, onBaselineChange, onOpenRun }: {
  comparison: ExperimentComparison
  baselineId?: string
  onBaselineChange: (id: string | undefined) => void
  onOpenRun: (id: string) => void
}) {
  const { runQuery, rows, labels, metricsById, catalog, paramCols, sort, toggleSort, pending } = comparison

  const columns: DataGridColumnDef<Run>[] = [
    {
      id: 'run', header: 'Baseline', meta: { minWidth: rows.some(run => run.name) ? 180 : 112 },
      cell: ({ row: { original: run } }) => (
        <Button
          size="sm"
          variant={baselineId === run.id ? 'default' : 'outline'}
          aria-label={`Baseline ${run.id}`}
          aria-pressed={baselineId === run.id}
          title={run.id}
          className="max-w-full"
          onClick={event => {
            event.stopPropagation()
            onBaselineChange(baselineId === run.id ? undefined : run.id)
          }}
        >
          <span className="truncate">{labels[run.id]}</span>
        </Button>
      ),
    },
    {
      id: 'status', header: 'Status', meta: { minWidth: 100 },
      cell: ({ row }) => <StatusBadge status={row.original.status} />,
    },
    ...catalog.metrics.map((field): DataGridColumnDef<Run> => {
      const { id, step, key, label, description } = field
      const isSorted = sort?.step === step && sort.key === key
      return {
        id: `metric_${id}`,
        header: () => (
          <Button
            variant="ghost"
            size="sm"
            className={`-ml-1 h-7 gap-1 text-xs font-medium ${isSorted ? 'text-primary' : ''}`}
            title={[`${step}/${key}`, description].filter(Boolean).join(': ')}
            onClick={() => toggleSort(step, key)}
          >
            {label}
            <ArrowUpDown className="h-3 w-3" />
            {isSorted && <span className="text-[10px]">{sort.order}</span>}
          </Button>
        ),
        meta: { minWidth: 110 },
        cell: ({ row }) => {
          const metrics = metricsById[row.original.id]
          if (!metrics) return <span>{pending ? 'Loading…' : 'Unavailable'}</span>
          const v = metrics[step]?.[key]
          const delta = baselineId && baselineId !== row.original.id
            ? fieldDelta(field, v, metricsById[baselineId]?.[step]?.[key])
            : undefined
          return (
            <div className="font-mono text-xs">
              <span title={v === undefined ? undefined : String(v)}>{v === undefined ? '—' : fmtField(field, v)}</span>
              {delta !== undefined && <div className="text-muted-foreground">Δ {delta}</div>}
            </div>
          )
        },
      }
    }),
    ...paramCols.map((field): DataGridColumnDef<Run> => ({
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
    })),
    {
      id: 'keep', header: 'Keep', meta: { minWidth: 64 },
      cell: ({ row }) => <KeepButton run={row.original} />,
    },
    {
      id: 'started_at', header: 'Started', meta: { minWidth: 130 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.started_at)}</span>,
    },
  ]

  return (
    <DataGrid
      data={rows}
      columns={columns}
      emptyMessage={runQuery.isSuccess ? 'No runs in this experiment.' : undefined}
      tableWidthMode="fill-last"
      rowHeight={44}
      rowCursor
      onRowClick={row => onOpenRun(row.id)}
    />
  )
}
