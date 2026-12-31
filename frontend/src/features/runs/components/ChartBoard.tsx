import { useEffect, useMemo, useState, type RefCallback } from 'react'
import { createDashboardEngine, type CoreEngineAPI } from '@loykin/dashboardkit'
import { DashboardGrid, useDashboardConfig, useLoadDashboard, usePanelDraftEditor } from '@loykin/dashboardkit/react'
import { DashboardPanel, FormField } from '@loykin/designkit'
import { ArrowUp, Pencil, Plus, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'
import { RowActions } from '@/shared/components/RowActions'
import { goalOfField, parameterAxes, type ChartField, type Curve, type MetricCatalog } from '../chart'
import { boardConfig, chartTitle, chartsOf, drawsSeveral, MAX_CHARTS, MAX_METRICS, newPanel, panelOf, specOf, withType, type ChartSpec } from '../chartBoard'
import type { ExperimentChart, Run } from '../types'
import { ChoiceSelect, CurveLines, MetricBars, MetricGroups, RunScatter } from './ExperimentCharts'

/** What the charts draw from. */
export interface BoardData {
  runs: Run[]
  labels: Record<string, string>
  catalog: MetricCatalog
  curves: Curve[]
  /** The runs whose curves were read. */
  curveRuns: Run[]
  curvesPending: boolean
  baselineId?: string
  onOpenRun: (id: string) => void
}

function ChartView({ spec, data }: { spec: ChartSpec; data: BoardData }) {
  const { runs, labels, catalog, curves, curveRuns, curvesPending, baselineId, onOpenRun } = data
  // An array has another identity each time the panel is read.
  const ids = spec.y.join('\n')
  const fields = useMemo(() => ids.split('\n').map(catalog.fieldOf), [ids, catalog])
  const y = fields[0]
  const x = useMemo(() => catalog.fieldOf(spec.x ?? ''), [spec.x, catalog])
  if (drawsSeveral(spec.type)) {
    return <MetricGroups runs={runs} labels={labels} fields={fields} stacked={spec.type === 'stacked'} baselineId={baselineId} onOpenRun={onOpenRun} fill />
  }
  if (spec.type === 'bars') {
    return <MetricBars runs={runs} labels={labels} field={y} goal={spec.goal ?? goalOfField(y)} baselineId={baselineId} onOpenRun={onOpenRun} fill />
  }
  if (spec.type === 'scatter') {
    return <RunScatter runs={runs} labels={labels} x={x} y={y} baselineId={baselineId} onOpenRun={onOpenRun} fill />
  }
  const curve = curves.find(item => item.id === y.id)
  if (!curve) {
    return <p className="text-sm text-muted-foreground">{curvesPending ? 'Loading…' : `None of the drawn runs recorded ${y.label} more than once.`}</p>
  }
  return <CurveLines curve={curve} axis={spec.x === 'time' ? 'time' : 'record'} runs={curveRuns} labels={labels} onOpenRun={onOpenRun} fill />
}

function ChartPanel({ spec, data, panelRef, actions }: {
  spec: ChartSpec
  data: BoardData
  panelRef?: RefCallback<HTMLElement>
  /** Shown while the board is edited. */
  actions?: { onEdit: () => void; onRemove: () => void }
}) {
  const title = chartTitle(spec, data.catalog.fieldOf)
  return (
    <section ref={panelRef} aria-label={title} className="h-full">
      <DashboardPanel
        title={title}
        editable={!!actions}
        // The kit shows the actions only under the pointer, where neither a keyboard nor a finger finds them.
        className={actions && 'cursor-grab [&_.opacity-0]:opacity-100'}
        headerRight={actions && (
          <RowActions>
            <IconButton icon={<Pencil />} label="Edit Chart" onClick={actions.onEdit} />
            <IconButton icon={<X />} label="Remove Chart" onClick={actions.onRemove} />
          </RowActions>
        )}
      >
        {/* While edited, a press on a chart moves it. */}
        <div className="h-full" inert={!!actions}><ChartView spec={spec} data={data} /></div>
      </DashboardPanel>
    </section>
  )
}

const typeItems: { value: ChartSpec['type']; label: string }[] = [
  { value: 'bars', label: 'Bars: One Metric per Run' },
  { value: 'stacked', label: 'Stacked Bars: Several Metrics' },
  { value: 'grouped', label: 'Grouped Bars: Several Metrics' },
  { value: 'curve', label: 'Learning Curve: a Line per Run' },
  { value: 'scatter', label: 'Scatter: a Point per Run' },
]
const axisItems = [{ value: 'record', label: 'Record Order' }, { value: 'time', label: 'Elapsed Time' }]
const goalItems = [{ value: 'lowest' as const, label: 'Lowest' }, { value: 'highest' as const, label: 'Highest' }]

/** Keeps a choice that no run has any more in its list. */
function withCurrent(items: { value: string; label: string }[], { id, label }: ChartField) {
  return items.some(item => item.value === id) ? items : [...items, { value: id, label }]
}

/** The metrics of one chart, in the order they are drawn. */
function MetricList({ ids, catalog, onChange }: { ids: string[]; catalog: MetricCatalog; onChange: (ids: string[]) => void }) {
  const others = catalog.metrics.filter(field => !ids.includes(field.id))
  return (
    <div className="w-full space-y-2">
      <ul aria-label="Metrics" className="max-w-lg divide-y divide-border rounded-md border border-border">
        {ids.map((id, i) => {
          const { label } = catalog.fieldOf(id)
          return (
            <li key={id} className="flex items-center gap-2 px-3 py-1 text-sm">
              <span className="min-w-0 flex-1 truncate" title={label}>{label}</span>
              <RowActions>
                <IconButton icon={<ArrowUp />} label={`Move ${label} Up`} disabled={i === 0}
                  onClick={() => onChange([...ids.slice(0, i - 1), id, ids[i - 1], ...ids.slice(i + 1)])} />
                <IconButton icon={<X />} label={`Remove ${label}`} disabled={ids.length === 1} onClick={() => onChange(ids.filter(other => other !== id))} />
              </RowActions>
            </li>
          )
        })}
      </ul>
      {others.length > 0 && ids.length < MAX_METRICS && (
        <ChoiceSelect id="chart-add-metric" label="Add Metric" value={null} placeholder="Select a metric"
          items={others.map(field => ({ value: field.id, label: field.label }))} onChange={id => onChange([...ids, id])} />
      )}
      {ids.length >= MAX_METRICS && <p className="text-sm text-muted-foreground">A chart has at most {MAX_METRICS} metrics.</p>}
    </div>
  )
}

/** Changes what one chart draws, with the result below the fields. Nothing changes on the board before it is applied. */
function ChartEditor({ engine, panelId, added, data, onClose }: {
  engine: CoreEngineAPI
  panelId: string
  /** Not on the board before this dialog: cancelling takes it away again. */
  added: boolean
  data: BoardData
  onClose: () => void
}) {
  const { instance, draftPanel, setDraft, apply } = usePanelDraftEditor(engine, panelId)
  const { metrics, fieldOf } = data.catalog
  const axes = useMemo(() => [...parameterAxes(data.runs), ...metrics], [data.runs, metrics])
  if (!instance) return null
  const spec = specOf(draftPanel ?? instance.config)
  const change = (next: Partial<ChartSpec>) => setDraft(panelOf({ ...spec, ...next }))
  const itemsOf = (fields: Pick<ChartField, 'id' | 'label'>[]) => fields.map(field => ({ value: field.id, label: field.label }))
  const yItems = withCurrent(itemsOf(spec.type === 'curve' ? data.curves : metrics), fieldOf(spec.y[0]))

  function cancel() {
    if (added) void engine.removePanel(panelId)
    onClose()
  }
  return (
    <Dialog open onOpenChange={open => { if (!open) cancel() }}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{added ? 'Add Chart' : 'Edit Chart'}</DialogTitle>
          <DialogDescription>Choose what to draw on each axis. The result is shown below.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap gap-3">
          <ChoiceSelect id="chart-type" label="Type" value={spec.type}
            items={typeItems.filter(item => item.value !== 'curve' || spec.type === 'curve' || data.curves.length > 0)}
            onChange={type => setDraft(panelOf(withType(spec, type, data.curves, axes)))} />
          <FormField label="Title" htmlFor="chart-title" className="w-64">
            <Input id="chart-title" maxLength={100} value={spec.title ?? ''} placeholder={chartTitle({ ...spec, title: undefined }, fieldOf)}
              onChange={event => change({ title: event.target.value })} />
          </FormField>
          {drawsSeveral(spec.type) ? <MetricList ids={spec.y} catalog={data.catalog} onChange={y => change({ y })} /> : (
            <ChoiceSelect id="chart-y" label={spec.type === 'bars' ? 'Metric' : 'Vertical Axis'} value={spec.y[0]} items={yItems}
              // The end that is good belongs to the metric.
              onChange={y => change({ y: [y], goal: undefined })} />
          )}
          {spec.type === 'curve' && (
            <ChoiceSelect id="chart-x" label="Horizontal Axis" value={spec.x ?? 'record'} items={axisItems} onChange={x => change({ x })} />
          )}
          {spec.type === 'scatter' && (
            <ChoiceSelect id="chart-x" label="Horizontal Axis" value={spec.x ?? ''} onChange={x => change({ x })}
              items={withCurrent(axes.map(({ id, label }) => ({ value: id, label: `${id.startsWith('param:') ? 'Parameter' : 'Metric'} ${label}` })), fieldOf(spec.x ?? ''))} />
          )}
          {spec.type === 'bars' && (
            <ChoiceSelect id="chart-goal" label="Best Value" value={spec.goal ?? goalOfField(fieldOf(spec.y[0]))} items={goalItems}
              onChange={goal => change({ goal })} />
          )}
        </div>
        <div className="h-80 min-w-0 rounded-md border border-border p-3" inert><ChartView spec={spec} data={data} /></div>
        <DialogSubmitFooter verb={added ? 'Add' : 'Save'} noun="chart" pending={false} onCancel={cancel}
          onSubmit={() => { void apply().then(onClose) }} />
      </DialogContent>
    </Dialog>
  )
}

/** One dashboard for as long as the board is shown; its owner gives another board another key. */
function useBoard(charts: ExperimentChart[]) {
  const [engine] = useState(() => createDashboardEngine({
    panels: typeItems.map(({ value, label }) => ({ id: value, name: label, optionsSchema: {} })),
  }))
  const [config] = useState(() => boardConfig(charts))
  useLoadDashboard(engine, config)
  useEffect(() => () => engine.abortAll(), [engine])
  return engine
}

/** The arranged charts in their places. */
export function ChartBoard({ charts, data }: { charts: ExperimentChart[]; data: BoardData }) {
  const engine = useBoard(charts)
  return (
    <DashboardGrid engine={engine} className="-mx-2">
      {({ config, ref }) => <ChartPanel spec={specOf(config)} data={data} panelRef={ref} />}
    </DashboardGrid>
  )
}

/** The same charts below each other, where two do not fit side by side. */
export function ChartStack({ charts, data }: { charts: ExperimentChart[]; data: BoardData }) {
  return (
    <div className="space-y-3">
      {charts.toSorted((a, b) => a.layout.y - b.layout.y || a.layout.x - b.layout.x).map(chart => (
        <div key={chart.id} className="h-96"><ChartPanel spec={chart} data={data} /></div>
      ))}
    </div>
  )
}

/** Moves, resizes, adds, changes and removes charts. The engine holds them until they are saved. */
export function ChartBoardEditor({ charts, data, pending, onSave, onCancel, onReset }: {
  charts: ExperimentChart[]
  data: BoardData
  pending: boolean
  onSave: (charts: ExperimentChart[]) => void
  onCancel: () => void
  /** Given when there are saved charts to delete. */
  onReset?: () => void
}) {
  const engine = useBoard(charts)
  const config = useDashboardConfig(engine)
  const [editing, setEditing] = useState<{ id: string; added: boolean }>()
  const metric = data.catalog.metrics[0]
  const full = !!config && config.panels.length >= MAX_CHARTS

  async function add() {
    if (!config) return
    const panel = newPanel(config, { type: 'bars', y: [metric.id] })
    await engine.addPanel(panel)
    setEditing({ id: panel.id, added: true })
  }
  return (
    <div className="space-y-3">
      <div className="sticky top-0 z-10 flex flex-wrap items-center gap-2 bg-background py-2">
        <Button size="sm" variant="outline" disabled={!config || !metric || full} onClick={() => void add()}><Plus />Add Chart</Button>
        {onReset && <Button size="sm" variant="outline" disabled={pending} onClick={onReset}>Reset to Default</Button>}
        <p className="text-sm text-muted-foreground">
          Drag a chart to move it, and its lower right corner to resize it.
          {full && ` An experiment has at most ${MAX_CHARTS} charts.`}
        </p>
        <div className="ml-auto flex gap-2">
          <Button size="sm" variant="outline" disabled={pending} onClick={onCancel}>Cancel</Button>
          <Button size="sm" disabled={pending || !config} onClick={() => config && onSave(chartsOf(config))}>{pending ? 'Saving…' : 'Save Charts'}</Button>
        </div>
      </div>
      <DashboardGrid engine={engine} editable className="-mx-2 select-none">
        {({ config, ref }) => (
          <ChartPanel spec={specOf(config)} data={data} panelRef={ref} actions={{
            onEdit: () => setEditing({ id: config.id, added: false }),
            onRemove: () => void engine.removePanel(config.id),
          }} />
        )}
      </DashboardGrid>
      {editing && <ChartEditor engine={engine} panelId={editing.id} added={editing.added} data={data} onClose={() => setEditing(undefined)} />}
    </div>
  )
}
