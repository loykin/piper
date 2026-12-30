import { useMemo } from 'react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { CurveCard, FieldSelect, MetricCard, RunScatter } from '@/features/runs/components/ExperimentCharts'
import { DifferencesOnlyButton, ExperimentNotices, ExperimentRuns } from '@/features/runs/components/ExperimentRuns'
import { RunDetailPanel } from '@/features/runs/components/RunDetailPanel'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { curves, firstRuns, guessGoal, metricFields, parameterAxes, type Goal } from '@/features/runs/chart'
import { parameterFields } from '@/features/runs/comparison'
import { useMetricHistories } from '@/features/runs/hooks'
import type { Run } from '@/features/runs/types'
import { useExperimentComparison } from '@/features/runs/useExperimentComparison'
import { useParams, useSearchParams } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

const CURVES = 10
const cards = 'grid gap-4 xl:grid-cols-2'

/** How each metric that was recorded more than once went, for the first runs of the table. */
function LearningCurves({ rows, labels, baselineId, onOpenRun }: {
  rows: Run[]
  labels: Record<string, string>
  baselineId?: string
  onOpenRun: (id: string) => void
}) {
  const runs = useMemo(() => firstRuns(rows, CURVES, baselineId), [rows, baselineId])
  const { data, failures } = useMetricHistories(runs)
  const drawn = useMemo(() => curves(Object.fromEntries(runs.map((run, i) => [run.id, data[i]?.points ?? []]))), [runs, data])
  if (drawn.length === 0 && failures.length === 0) return null
  return (
    <DataBodyTemplate.Group title="Learning Curves">
      <div className="space-y-3">
        {failures.length > 0 && (
          <QueryErrorNotice message="Failed to load some curves" error={failures[0].error} onRetry={() => failures.forEach(query => void query.refetch())} />
        )}
        <p className="text-sm text-muted-foreground">
          Every value a run recorded, in order: one per epoch when the step prints one per epoch.
          {rows.length > runs.length && ` The first ${runs.length} runs of the table are drawn; sort the table by a metric to draw others.`}
          {data.some(history => history?.truncated) && ' Some runs have more records than are drawn.'}
        </p>
        <div className={cards}>
          {drawn.map(curve => <CurveCard key={curve.id} curve={curve} runs={runs} labels={labels} onOpenRun={onOpenRun} />)}
        </div>
      </div>
    </DataBodyTemplate.Group>
  )
}

/** The charts and the table of one experiment. What is chosen is in the URL, so a link shows the same. */
function ExperimentCompare({ experiment }: { experiment: string }) {
  const { open } = useSidePanel()
  const [search, setSearch] = useSearchParams()
  const comparison = useExperimentComparison(experiment)
  const { rows, labels, metricsById, pending, runQuery } = comparison
  const metrics = useMemo(() => metricFields(metricsById), [metricsById])
  const parameters = useMemo(() => parameterAxes(rows), [rows])
  /** Parameters that vary but not as numbers have no axis. */
  const otherParameters = useMemo(() => {
    const drawn = new Set(parameters.map(field => field.label))
    return parameterFields(rows, true).map(field => `${field.step}/${field.key}`).filter(label => !drawn.has(label))
  }, [rows, parameters])

  const baselineId = search.get('baseline') ?? undefined
  const metric = metrics.find(field => field.id === search.get('metric')) ?? metrics[0]
  const y = metrics.find(field => field.id === search.get('y')) ?? metrics[0]
  const x = metrics.find(field => field.id === search.get('x')) ?? metrics.find(field => field !== y) ?? y
  const goalOf = (id: string): Goal | undefined => {
    const goal = search.get(`best:${id}`)
    return goal === 'lowest' || goal === 'highest' ? goal : undefined
  }

  function choose(name: string, value: string | undefined) {
    const next = new URLSearchParams(search)
    if (value) next.set(name, value)
    else next.delete(name)
    setSearch(next, { replace: true })
  }
  const openRun = (id: string) => open(<RunDetailPanel id={id} />, { size: 480 })

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[experiment]} />} />}
      title={experiment}
      description="Compare the runs of this experiment. Click a bar, a point or a row to open its run."
    >
      <DataBodyTemplate.Group title="Runs">
        <div className="space-y-3">
          <ExperimentNotices comparison={comparison} />
          <div className="flex flex-wrap items-center gap-3">
            <DifferencesOnlyButton comparison={comparison} />
            <p className="text-sm text-muted-foreground">Select a run to compare with it. Highlighted inputs differ from defaults.</p>
          </div>
          <ExperimentRuns
            comparison={comparison}
            baselineId={baselineId}
            onBaselineChange={id => choose('baseline', id)}
            onOpenRun={openRun}
          />
        </div>
      </DataBodyTemplate.Group>
      {metric ? (
        <>
          <DataBodyTemplate.Group title="Metrics">
            <div className={cards}>
              {metrics.map(field => (
                <MetricCard key={field.id} runs={rows} labels={labels} field={field} baselineId={baselineId} onOpenRun={openRun}
                  goal={goalOf(field.id) ?? guessGoal(field)} onGoalChange={goal => choose(`best:${field.id}`, goal)} />
              ))}
            </div>
          </DataBodyTemplate.Group>
          <LearningCurves rows={rows} labels={labels} baselineId={baselineId} onOpenRun={openRun} />
          {(parameters.length > 0 || otherParameters.length > 0) && (
            <DataBodyTemplate.Group title="Parameter Effects">
              <div className="space-y-3">
                <FieldSelect id="effect-metric" label="Metric" fields={metrics} value={metric} onChange={id => choose('metric', id)} />
                {otherParameters.length > 0 && (
                  <p className="text-sm text-muted-foreground">Not numbers, so only in the table: {otherParameters.join(', ')}.</p>
                )}
                <div className={cards}>
                  {parameters.map(parameter => (
                    <section key={parameter.id} aria-label={`Effect of ${parameter.label}`} className="min-w-0 space-y-2 rounded-md border border-border p-4">
                      <h3 className="truncate text-sm font-medium" title={parameter.label}>{parameter.label}</h3>
                      <RunScatter runs={rows} labels={labels} x={parameter} y={metric} baselineId={baselineId} onOpenRun={openRun} />
                    </section>
                  ))}
                </div>
              </div>
            </DataBodyTemplate.Group>
          )}
          {metrics.length > 1 && (
            <DataBodyTemplate.Group title="Metric Against Metric">
              <div className="space-y-3">
                <div className="flex flex-wrap gap-3">
                  <FieldSelect id="scatter-x" label="Horizontal Axis" fields={metrics} value={x} onChange={id => choose('x', id)} />
                  <FieldSelect id="scatter-y" label="Vertical Axis" fields={metrics} value={y} onChange={id => choose('y', id)} />
                </div>
                <RunScatter runs={rows} labels={labels} x={x} y={y} baselineId={baselineId} onOpenRun={openRun} />
              </div>
            </DataBodyTemplate.Group>
          )}
        </>
      ) : runQuery.isSuccess && !pending && rows.length > 0 && (
        <DataBodyTemplate.Group title="Charts">
          <p className="text-sm text-muted-foreground">No run has recorded a metric yet.</p>
        </DataBodyTemplate.Group>
      )}
    </DataBodyTemplate>
  )
}

export default function ExperimentComparePage() {
  const { name = '' } = useParams<{ name: string }>()
  return (
    <SidePanelProvider>
      <ExperimentCompare key={name} experiment={name} />
    </SidePanelProvider>
  )
}
