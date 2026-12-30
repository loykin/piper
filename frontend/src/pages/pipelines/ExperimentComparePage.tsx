import { useMemo } from 'react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { FieldSelect, MetricBars, RunScatter } from '@/features/runs/components/ExperimentCharts'
import { DifferencesOnlyButton, ExperimentNotices, ExperimentRuns } from '@/features/runs/components/ExperimentRuns'
import { RunDetailPanel } from '@/features/runs/components/RunDetailPanel'
import { metricFields, parameterAxes } from '@/features/runs/chart'
import { useExperimentComparison } from '@/features/runs/useExperimentComparison'
import { useParams, useSearchParams } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

/** The charts and the table of one experiment. What is chosen is in the URL, so a link shows the same. */
function ExperimentCompare({ experiment }: { experiment: string }) {
  const { open } = useSidePanel()
  const [search, setSearch] = useSearchParams()
  const comparison = useExperimentComparison(experiment)
  const { rows, labels, metricsById, pending, runQuery } = comparison
  const metrics = useMemo(() => metricFields(metricsById), [metricsById])
  const parameters = useMemo(() => parameterAxes(rows), [rows])
  const axes = [...parameters, ...metrics]

  const baselineId = search.get('baseline') ?? undefined
  const metric = metrics.find(field => field.id === search.get('metric')) ?? metrics[0]
  const y = metrics.find(field => field.id === search.get('y')) ?? metric
  const x = axes.find(field => field.id === search.get('x')) ?? parameters[0] ?? metrics.find(field => field !== y) ?? y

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
          <DataBodyTemplate.Group title="Metric by Run">
            <div className="space-y-3">
              <FieldSelect id="bar-metric" label="Metric" fields={metrics} value={metric} onChange={id => choose('metric', id)} />
              <MetricBars runs={rows} labels={labels} field={metric} baselineId={baselineId} onOpenRun={openRun} />
            </div>
          </DataBodyTemplate.Group>
          <DataBodyTemplate.Group title="Relation">
            <div className="space-y-3">
              <div className="flex flex-wrap gap-3">
                <FieldSelect id="scatter-x" label="Horizontal Axis" fields={axes} value={x} onChange={id => choose('x', id)} />
                <FieldSelect id="scatter-y" label="Vertical Axis" fields={metrics} value={y} onChange={id => choose('y', id)} />
              </div>
              <RunScatter runs={rows} labels={labels} x={x} y={y} baselineId={baselineId} onOpenRun={openRun} />
            </div>
          </DataBodyTemplate.Group>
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
