import { useMemo, useRef, useState } from 'react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { Download, LayoutDashboard, Upload } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useCan } from '@/features/projects/access'
import { ChartBoard, ChartBoardEditor, ChartStack } from '@/features/runs/components/ChartBoard'
import { CurveCard, FieldSelect, MetricCard, RunScatter } from '@/features/runs/components/ExperimentCharts'
import { DescriptionText, ExperimentDescription } from '@/features/runs/components/ExperimentDescription'
import { RunOutputs } from '@/features/runs/components/RunOutputs'
import { DifferencesOnlyButton, ExperimentNotices, ExperimentRuns } from '@/features/runs/components/ExperimentRuns'
import { RunDetailPanel } from '@/features/runs/components/RunDetailPanel'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { curves, firstRuns, goalOfField, parameterAxes, type Goal, type MetricCatalog } from '@/features/runs/chart'
import { defaultCharts } from '@/features/runs/chartBoard'
import { parameterFields } from '@/features/runs/comparison'
import { readPageFile, writePageFile } from '@/features/runs/pageFile'
import { useExperimentCharts, useMetricHistories, useSaveExperimentCharts } from '@/features/runs/hooks'
import type { ExperimentChart, Run } from '@/features/runs/types'
import { useExperimentComparison } from '@/features/runs/useExperimentComparison'
import { useParams, useSearchParams } from '@/lib/router'
import { ApiError } from '@/lib/api'
import { errorMessage } from '@/lib/format'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { useMediaQuery } from '@/shared/hooks/useMediaQuery'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

const CURVES = 10
const cards = 'grid gap-4 xl:grid-cols-2'

/** The curves of the first runs of the table, read only when they are drawn. */
function useCurves(rows: Run[], baselineId: string | undefined, catalog: MetricCatalog, enabled: boolean) {
  const runs = useMemo(() => enabled ? firstRuns(rows, CURVES, baselineId) : [], [rows, baselineId, enabled])
  const { data, failures, pending } = useMetricHistories(runs)
  const drawn = useMemo(() => curves(Object.fromEntries(runs.map((run, i) => [run.id, data[i]?.points ?? []])), catalog), [runs, data, catalog])
  return { runs, curves: drawn, failures, pending, truncated: data.some(history => history?.truncated) }
}

function CurveNotice({ read, total }: { read: ReturnType<typeof useCurves>; total: number }) {
  const { runs, failures, truncated } = read
  return (
    <>
      {failures.length > 0 && (
        <QueryErrorNotice message="Failed to load some curves" error={failures[0].error} onRetry={() => failures.forEach(query => void query.refetch())} />
      )}
      <p className="text-sm text-muted-foreground">
        Learning curves have every value a run recorded, in order: one per epoch when the step prints one per epoch.
        {total > runs.length && ` The first ${runs.length} runs of the table are drawn; sort the table by a metric to draw others.`}
        {truncated && ' Some runs have more records than are drawn.'}
      </p>
    </>
  )
}

/** The charts and the table of one experiment. What is chosen is in the URL, so a link shows the same. */
function ExperimentCompare({ experiment }: { experiment: string }) {
  const { open } = useSidePanel()
  const [search, setSearch] = useSearchParams()
  const comparison = useExperimentComparison(experiment)
  const { rows, labels, catalog, pending, runQuery } = comparison
  const { metrics } = catalog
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

  const can = useCan()
  const narrow = useMediaQuery('(max-width: 900px)')
  const board = useExperimentCharts(experiment)
  const save = useSaveExperimentCharts(experiment)
  const reset = useSaveExperimentCharts(experiment)
  /** The description is the one of an imported page; else the stored one stays. */
  const [editing, setEditing] = useState<{ description?: string; imported: boolean; charts: ExperimentChart[]; revision?: string }>()
  const importInput = useRef<HTMLInputElement>(null)
  const [importError, setImportError] = useState<string>()
  const [refused, setRefused] = useState<ExperimentChart[]>()
  const [resetting, setResetting] = useState(false)
  // Once drawn the charts stay: the metrics of a run that joins are read beside them.
  const [drawn, setDrawn] = useState(false)
  if (!drawn && runQuery.isSuccess && !pending) setDrawn(true)
  const saved = board.data?.charts
  const arranged = search.get('charts') !== 'default' ? saved : undefined
  const drawsCurves = editing || !arranged || arranged.some(chart => chart.type === 'curve')
  const read = useCurves(rows, baselineId, catalog, !!drawsCurves)
  const boardData = { runs: rows, labels, catalog, curves: read.curves, curveRuns: read.runs, curvesPending: read.pending, baselineId, onOpenRun: openRun }

  /** The arranged charts, or the default ones as they are now. */
  const presentCharts = () => saved ?? defaultCharts({ metrics, curves: read.curves, parameters, metric, x, y, goalOf })
  const description = editing?.description ?? board.data?.description
  function edit(page?: ReturnType<typeof readPageFile>) {
    setImportError(undefined)
    setEditing({ description: page?.description, imported: !!page, charts: page?.charts ?? presentCharts(), revision: board.data?.revision })
    choose('charts', undefined)
  }
  function exportPage() {
    const url = URL.createObjectURL(new Blob([writePageFile(experiment, { description: board.data?.description, charts: presentCharts() })], { type: 'application/json' }))
    const link = document.createElement('a')
    link.href = url
    link.download = `${experiment.replace(/[\\/:*?"<>|]/g, '_')}.json`
    link.click()
    URL.revokeObjectURL(url)
  }
  /** Shows what the file has in the editor; nothing is stored before it is saved there. */
  async function importPage(file: File) {
    try {
      edit(readPageFile(await file.text()))
    } catch (error) {
      setImportError(`Failed to import ${file.name}: ${errorMessage(error)}`)
    }
  }
  function saveCharts(charts: ExperimentChart[], revision: string | undefined, stored = board.data) {
    save.mutate({ description: editing?.description ?? stored?.description, charts, revision }, {
      onSuccess: () => { setEditing(undefined); setRefused(undefined) },
      onError: error => { if (error instanceof ApiError && error.status === 409) setRefused(charts) },
    })
  }
  /** Over what somebody else saved in the meantime, at the revision it has now. */
  async function replaceCharts() {
    const { data, isSuccess } = await board.refetch()
    if (isSuccess && refused) saveCharts(refused, data?.revision, data)
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[experiment]} />} />}
      title={experiment}
      description="Compare the runs of this experiment. Click a bar, a point or a row to open its run."
    >
      {editing
        ? description && <DescriptionText text={description} />
        : board.isSuccess && <ExperimentDescription experiment={experiment} page={board.data} canEdit={can('PUT /experiment-charts/{experiment}')} />}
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
      {board.isError && <QueryErrorNotice message="Failed to load the description and the arranged charts" error={board.error} onRetry={() => void board.refetch()} />}
      {rows.length > 0 && !board.isPending && drawn && (editing || !narrow) && (
        <div className="flex flex-wrap items-center gap-2">
          {!editing && !board.isError && can('PUT /experiment-charts/{experiment}') && (
            <Button size="sm" variant="outline" disabled={read.pending || pending} onClick={() => edit()}><LayoutDashboard />Edit Charts</Button>
          )}
          {!editing && saved && (
            <Button size="sm" variant="ghost" onClick={() => choose('charts', arranged ? 'default' : undefined)}>
              {arranged ? 'Show Default Charts' : 'Show Arranged Charts'}
            </Button>
          )}
          {!editing && !board.isError && (
            <div className="ml-auto flex gap-2">
              {can('PUT /experiment-charts/{experiment}') && (
                <>
                  <input ref={importInput} type="file" accept=".json,application/json" hidden aria-label="File to Import"
                    onChange={event => {
                      const file = event.target.files?.[0]
                      event.target.value = ''
                      if (file) void importPage(file)
                    }} />
                  <Button size="sm" variant="outline" disabled={read.pending || pending} onClick={() => importInput.current?.click()}><Upload />Import</Button>
                </>
              )}
              <Button size="sm" variant="outline" disabled={read.pending || pending} onClick={exportPage}><Download />Export</Button>
            </div>
          )}
        </div>
      )}
      {importError && !editing && <p role="alert" className="text-sm text-destructive">{importError}</p>}
      {editing ? (
        <DataBodyTemplate.Group title="Charts">
          <div className="space-y-3">
            {save.isError && !refused && <QueryErrorNotice message="Failed to save the charts" error={save.error} />}
            <ChartBoardEditor charts={editing.charts} imported={editing.imported} data={boardData} pending={save.isPending}
              onSave={charts => saveCharts(charts, editing.revision)}
              onCancel={() => { save.reset(); setEditing(undefined) }}
              onReset={saved ? () => setResetting(true) : undefined} />
          </div>
        </DataBodyTemplate.Group>
      ) : arranged ? (
        <DataBodyTemplate.Group title="Charts">
          <div className="space-y-3">
            {drawsCurves && <CurveNotice read={read} total={rows.length} />}
            {arranged.length === 0 && <p className="text-sm text-muted-foreground">All charts were removed.</p>}
            {drawn && (narrow
              ? <ChartStack charts={arranged} data={boardData} />
              : <ChartBoard key={board.data?.revision} charts={arranged} data={boardData} />)}
          </div>
        </DataBodyTemplate.Group>
      ) : !board.isPending && metric ? (
        <>
          <DataBodyTemplate.Group title="Metrics">
            <div className={cards}>
              {metrics.map(field => (
                <MetricCard key={field.id} runs={rows} labels={labels} field={field} baselineId={baselineId} onOpenRun={openRun}
                  goal={goalOf(field.id) ?? goalOfField(field)} onGoalChange={goal => choose(`best:${field.id}`, goal)} />
              ))}
            </div>
          </DataBodyTemplate.Group>
          {(read.curves.length > 0 || read.failures.length > 0) && (
            <DataBodyTemplate.Group title="Learning Curves">
              <div className="space-y-3">
                <CurveNotice read={read} total={rows.length} />
                <div className={cards}>
                  {read.curves.map(curve => <CurveCard key={curve.id} curve={curve} runs={read.runs} labels={labels} onOpenRun={openRun} />)}
                </div>
              </div>
            </DataBodyTemplate.Group>
          )}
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
      ) : !metric && runQuery.isSuccess && !pending && rows.length > 0 && (
        <DataBodyTemplate.Group title="Charts">
          <p className="text-sm text-muted-foreground">No run has recorded a metric yet. Edit Charts draws a file that every run kept.</p>
        </DataBodyTemplate.Group>
      )}
      {!editing && drawn && rows.length > 0 && (
        <DataBodyTemplate.Group title="Outputs">
          <RunOutputs file={search.get('output') ?? undefined} onFileChange={file => choose('output', file)}
            runs={rows} labels={labels} baselineId={baselineId} onOpenRun={openRun} />
        </DataBodyTemplate.Group>
      )}
      <ConfirmDialog open={!!refused} verb="Replace" noun="arrangement" pending={save.isPending || board.isFetching}
        error={save.isError && !(save.error instanceof ApiError && save.error.status === 409) ? save.error.message : undefined}
        description="Somebody else changed the page of this experiment while you edited it. Replacing removes their changes; cancel to keep editing yours."
        onCancel={() => setRefused(undefined)} onConfirm={() => void replaceCharts()} />
      <ConfirmDialog open={resetting} verb="Delete" noun="arrangement" pending={reset.isPending} error={reset.error?.message}
        description="Everybody in the project sees the default charts of this experiment again. The description stays."
        onCancel={() => { reset.reset(); setResetting(false) }}
        onConfirm={() => reset.mutate({ description: board.data?.description, revision: board.data?.revision }, { onSuccess: () => { setResetting(false); setEditing(undefined) } })} />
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
