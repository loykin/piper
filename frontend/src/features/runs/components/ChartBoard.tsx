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
import { LeaveDialog } from '@/shared/components/LeaveDialog'
import { RowActions } from '@/shared/components/RowActions'
import { goalOfField, parameterAxes, sideBySide, type ChartField, type Curve, type MetricCatalog } from '../chart'
import { boardConfig, chartTitle, chartsOf, drawsSeveral, MAX_CHARTS, MAX_METRICS, newPanel, panelOf, plainChart, specOf, tableTypes, withTableType, withType, type ChartSpec } from '../chartBoard'
import { useRunsArtifacts, useRunTables } from '../hooks'
import { columnId, columnName, commonColumns, commonFiles, drawnSeries, isOutputFile } from '../tables'
import type { ExperimentChart, Run, RunTableColumn } from '../types'
import { hexColor, useSeriesColor } from '../useChart'
import { ChoiceSelect, CurveLines, MetricBars, MetricGroups, RunScatter } from './ExperimentCharts'
import { OutputChart } from './RunOutputs'
import { MetricPies, TableChart } from './RunTables'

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
  const { runs, labels, baselineId, onOpenRun } = data
  if (spec.file && spec.type === 'output') return <OutputChart file={spec.file} runs={runs} labels={labels} baselineId={baselineId} onOpenRun={onOpenRun} />
  if (spec.file) return <TableChart spec={{ ...spec, file: spec.file }} runs={runs} labels={labels} baselineId={baselineId} onOpenRun={onOpenRun} />
  return <MetricChart spec={spec} data={data} />
}

function MetricChart({ spec, data }: { spec: ChartSpec; data: BoardData }) {
  const { runs, labels, catalog, curves, curveRuns, curvesPending, baselineId, onOpenRun } = data
  // An array has another identity each time the panel is read.
  const ids = spec.y.join('\n')
  const fields = useMemo(() => ids.split('\n').map(catalog.fieldOf), [ids, catalog])
  const y = fields[0]
  const x = useMemo(() => catalog.fieldOf(spec.x ?? ''), [spec.x, catalog])
  if (spec.type === 'pie') return <MetricPies fields={fields} colors={spec.colors} runs={runs} labels={labels} baselineId={baselineId} onOpenRun={onOpenRun} />
  if (drawsSeveral(spec.type)) {
    return <MetricGroups runs={runs} labels={labels} fields={fields} colors={spec.colors} stacked={spec.type === 'stacked'} baselineId={baselineId} onOpenRun={onOpenRun} fill />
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
  { value: 'pie', label: 'Pie: Several Metrics' },
]
const tableTypeItems: { value: ChartSpec['type']; label: string }[] = [
  { value: 'stacked', label: 'Stacked Bars: by Category' },
  { value: 'grouped', label: 'Grouped Bars: by Category' },
  { value: 'line', label: 'Line: over a Time or a Number' },
  { value: 'histogram', label: 'Histogram: How a Column Spreads' },
  { value: 'pie', label: 'Pie: Parts of a Whole' },
  { value: 'table', label: 'Table: As It Is' },
]
const outputTypeItems: typeof tableTypeItems = [{ value: 'output', label: 'File: As It Is' }]
const NONE = 'none'
/** Stands for no file in the list of data. */
const METRICS = 'metrics'
const NO_RUNS: Run[] = []
const axisItems = [{ value: 'record', label: 'Record Order' }, { value: 'time', label: 'Elapsed Time' }]
const goalItems = [{ value: 'lowest' as const, label: 'Lowest' }, { value: 'highest' as const, label: 'Highest' }]

/** Keeps a choice that no run has any more in its list. */
function withCurrent(items: { value: string; label: string }[], { id, label }: ChartField) {
  return items.some(item => item.value === id) ? items : [...items, { value: id, label }]
}

/** The metrics or columns of one chart, in the order they are drawn. */
function DrawnList({ noun, ids, fields, labelOf, empty, onChange }: {
  noun: 'metric' | 'column'
  ids: string[]
  fields: { id: string; label: string }[]
  labelOf: (id: string) => string
  /** What none means, where a chart may have none. */
  empty?: string
  onChange: (ids: string[]) => void
}) {
  const others = fields.filter(field => !ids.includes(field.id))
  const most = empty ? 50 : MAX_METRICS
  const title = noun === 'metric' ? 'Metric' : 'Column'
  return (
    <div className="w-full space-y-2">
      {ids.length === 0 && <p className="text-sm text-muted-foreground">{empty}</p>}
      <ul aria-label={`${title}s`} hidden={ids.length === 0} className="max-w-lg divide-y divide-border rounded-md border border-border">
        {ids.map((id, i) => {
          const label = labelOf(id)
          return (
            <li key={id} className="flex items-center gap-2 px-3 py-1 text-sm">
              <span className="min-w-0 flex-1 truncate" title={label}>{label}</span>
              <RowActions>
                <IconButton icon={<ArrowUp />} label={`Move ${label} Up`} disabled={i === 0}
                  onClick={() => onChange([...ids.slice(0, i - 1), id, ids[i - 1], ...ids.slice(i + 1)])} />
                <IconButton icon={<X />} label={`Remove ${label}`} disabled={ids.length === 1 && !empty} onClick={() => onChange(ids.filter(other => other !== id))} />
              </RowActions>
            </li>
          )
        })}
      </ul>
      {others.length > 0 && ids.length < most && (
        <ChoiceSelect id={`chart-add-${noun}`} label={`Add ${title}`} value={null} placeholder={`Select a ${noun}`}
          items={others.map(field => ({ value: field.id, label: field.label }))} onChange={id => onChange([...ids, id])} />
      )}
      {ids.length >= most && <p className="text-sm text-muted-foreground">A chart has at most {most} {noun}s.</p>}
    </div>
  )
}

/** What a chart draws of a file: the columns its type needs. */
function TableFields({ spec, columns, onChange }: { spec: ChartSpec; columns: RunTableColumn[]; onChange: (next: Partial<ChartSpec>) => void }) {
  const { type, x, y, series } = spec
  const fields = (types?: RunTableColumn['type'][]) => columns
    .filter(column => !types || types.includes(column.type)).map(column => ({ id: columnId(column.name), label: column.name }))
  const choice = (id: string, label: string, value: string | undefined, items: ReturnType<typeof fields>, change: (id: string) => void) => (
    <ChoiceSelect id={id} label={label} value={value ?? null} onChange={change}
      items={(value && !items.some(item => item.id === value) ? [...items, { id: value, label: columnName(value) }] : items).map(item => ({ value: item.id, label: item.label }))} />
  )
  if (type === 'table') {
    return <DrawnList noun="column" ids={y} fields={fields()} labelOf={columnName} empty="All columns are shown. Add some to show only those." onChange={y => onChange({ y })} />
  }
  if (type === 'histogram') return choice('chart-y', 'Column', y[0], fields(['number']), id => onChange({ y: [id] }))
  const numbers = fields(['number']).filter(field => field.id !== x)
  const setX = (id: string) => {
    const kept = y.filter(other => other !== id)
    onChange({ x: id, colors: type === 'pie' ? undefined : spec.colors, series: series === id ? undefined : series, y: kept.length > 0 ? kept : fields(['number']).filter(field => field.id !== id).slice(0, 1).map(field => field.id) })
  }
  // An axis must leave a number to draw.
  const axes = fields(type === 'line' ? ['time', 'number'] : undefined).filter(axis => fields(['number']).some(field => field.id !== axis.id))
  return (
    <>
      {choice('chart-x', type === 'line' ? 'Horizontal Axis' : 'Category', x, axes, setX)}
      {type === 'pie' ? choice('chart-y', 'Value', y[0], numbers, id => onChange({ y: [id] })) : <>
        {y.length === 1 && (
          <ChoiceSelect id="chart-series" label="Split By" value={series ?? NONE} onChange={id => onChange({ series: id === NONE ? undefined : id, colors: undefined })}
            items={[{ value: NONE, label: 'Nothing' }, ...fields().filter(({ id }) => id !== x && id !== y[0]).map(({ id, label }) => ({ value: id, label }))]} />
        )}
        {series === undefined
          ? <DrawnList noun="column" ids={y} fields={numbers} labelOf={columnName} onChange={y => onChange({ y })} />
          : choice('chart-y', 'Column', y[0], numbers.filter(field => field.id !== series), id => onChange({ y: [id] }))}
      </>}
    </>
  )
}

/** A color for each name in the chart; one that nobody chose has that of its place. */
function ColorFields({ series, colors, onChange }: {
  series: { id: string; label: string }[]
  colors: ChartSpec['colors']
  onChange: (colors: ChartSpec['colors']) => void
}) {
  const colorOf = useSeriesColor(colors)
  return (
    <fieldset className="w-full">
      <legend className="mb-1 text-sm font-medium">Colors</legend>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {series.map(({ id, label }, i) => (
          <label key={id} className="inline-flex max-w-full min-w-0 items-center gap-1.5 text-sm">
            <input type="color" aria-label={`Color of ${label}`} className="h-6 w-8 shrink-0 cursor-pointer rounded border border-border bg-transparent p-0.5"
              value={hexColor(colorOf(id, i))} onChange={event => onChange({ ...colors, [id]: event.target.value })} />
            <span className="truncate" title={label}>{label}</span>
          </label>
        ))}
        {colors && <Button size="sm" variant="ghost" onClick={() => onChange(undefined)}>Use Default Colors</Button>}
      </div>
    </fieldset>
  )
}

/** Changes what one chart draws, with the result below the fields. Nothing changes on the board before it is applied. */
function ChartEditor({ engine, panelId, added, data, files, onClose }: {
  engine: CoreEngineAPI
  panelId: string
  /** Not on the board before this dialog: cancelling takes it away again. */
  added: boolean
  data: BoardData
  /** The files the runs kept that a chart can draw. */
  files: { path: string; runs: number }[]
  onClose: () => void
}) {
  const { instance, draftPanel, setDraft, apply } = usePanelDraftEditor(engine, panelId)
  const { metrics, fieldOf } = data.catalog
  const axes = useMemo(() => [...parameterAxes(data.runs), ...metrics], [data.runs, metrics])
  const spec = instance && specOf(draftPanel ?? instance.config)
  const read = useMemo(() => sideBySide(data.runs, data.baselineId), [data.runs, data.baselineId])
  const tables = useRunTables(spec?.file && spec.type !== 'output' ? read : NO_RUNS, spec?.file ?? '')
  const columns = useMemo(() => commonColumns(tables.flatMap(query => query.data ?? [])), [tables])
  if (!spec) return null
  const series = !spec.file ? drawsSeveral(spec.type) ? spec.y.map(id => ({ id, label: fieldOf(id).label })) : []
    : drawnSeries(spec.type, read.flatMap((run, i) => tables[i]?.data ? [{ run: run.id, table: tables[i].data }] : []), { ...spec, file: spec.file })
  const change = (next: Partial<ChartSpec>) => setDraft(panelOf({ ...spec, ...next }))
  const paths = spec.file && !files.some(file => file.path === spec.file) ? [...files.map(file => file.path), spec.file] : files.map(file => file.path)
  const dataItems = [
    ...(metrics.length > 0 || !spec.file ? [{ value: METRICS, label: 'Metrics' }] : []),
    ...paths.map(path => ({ value: path, label: path })),
  ]
  const itemsOf = (fields: Pick<ChartField, 'id' | 'label'>[]) => fields.map(field => ({ value: field.id, label: field.label }))
  const yItems = spec.file ? [] : withCurrent(itemsOf(spec.type === 'curve' ? data.curves : metrics), fieldOf(spec.y[0]))

  function cancel() {
    if (added) void engine.removePanel(panelId)
    onClose()
  }
  return (
    <Dialog open onOpenChange={open => { if (!open) cancel() }}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{added ? 'Add Chart' : 'Edit Chart'}</DialogTitle>
          <DialogDescription>Choose what to draw, then how. The result is shown below.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap gap-3">
          <ChoiceSelect id="chart-data" label="Data" value={spec.file ?? METRICS} items={dataItems}
            onChange={value => setDraft(panelOf(value === METRICS
              ? { type: 'bars', title: spec.title, y: [metrics[0].id] }
              : { ...plainChart(value), title: spec.title }))} />
          {spec.file ? (
            <ChoiceSelect id="chart-type" label="Type" value={spec.type}
              items={spec.type === 'output' ? outputTypeItems : tableTypeItems.filter(item => item.value === spec.type || tableTypes(columns).includes(item.value))}
              onChange={type => setDraft(panelOf(withTableType(spec, type, columns)))} />
          ) : (
            <ChoiceSelect id="chart-type" label="Type" value={spec.type}
              items={typeItems.filter(item => item.value !== 'curve' || spec.type === 'curve' || data.curves.length > 0)}
              onChange={type => setDraft(panelOf(withType(spec, type, data.curves, axes)))} />
          )}
          <FormField label="Title" htmlFor="chart-title" className="w-64">
            <Input id="chart-title" maxLength={100} value={spec.title ?? ''} placeholder={chartTitle({ ...spec, title: undefined }, fieldOf)}
              onChange={event => change({ title: event.target.value })} />
          </FormField>
          {spec.type === 'output' ? null : spec.file ? <TableFields spec={spec} columns={columns} onChange={change} /> : drawsSeveral(spec.type) ? (
            <DrawnList noun="metric" ids={spec.y} fields={metrics} labelOf={id => fieldOf(id).label} onChange={y => change({ y })} />
          ) : (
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
        {series.length > 0 && <ColorFields series={series} colors={spec.colors} onChange={colors => change({ colors })} />}
        {spec.type === 'pie' && <p className="text-sm text-muted-foreground">Stacked bars show the same parts, and differences between runs are easier to see in them.</p>}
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
    panels: [...typeItems, ...outputTypeItems, ...tableTypeItems.filter(item => !typeItems.some(other => other.value === item.value))].map(({ value, label }) => ({ id: value, name: label, optionsSchema: {} })),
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

/** The same text for the same charts, whatever order their keys have. */
const sortedCharts = (charts: ExperimentChart[]) => charts.map(({ id, layout: { x, y, w, h }, ...spec }) => [id, x, y, w, h, panelOf(spec).title, spec.type, spec.file, spec.x, spec.y, spec.series, spec.goal, spec.colors])

/** Moves, resizes, adds, changes and removes charts. The engine holds them until they are saved. */
export function ChartBoardEditor({ charts, imported, data, pending, onSave, onCancel, onReset }: {
  charts: ExperimentChart[]
  /** The charts are those of a file, which nobody saved here yet. */
  imported: boolean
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
  const metric: ChartField | undefined = data.catalog.metrics[0]
  const listed = useRunsArtifacts(useMemo(() => sideBySide(data.runs, data.baselineId), [data.runs, data.baselineId]))
  const files = useMemo(() => commonFiles(listed.flatMap(query => query.data ? [query.data] : []), isOutputFile), [listed])
  const full = !!config && config.panels.length >= MAX_CHARTS
  const started = useMemo(() => JSON.stringify(sortedCharts(charts)), [charts])
  const unsaved = imported || !!editing || !!config && JSON.stringify(sortedCharts(chartsOf(config))) !== started

  async function add() {
    if (!config) return
    const panel = newPanel(config, metric ? { type: 'bars', y: [metric.id] } : plainChart(files[0].path))
    await engine.addPanel(panel)
    setEditing({ id: panel.id, added: true })
  }
  return (
    <div className="space-y-3">
      <div className="sticky top-0 z-10 flex flex-wrap items-center gap-2 bg-background py-2">
        <Button size="sm" variant="outline" disabled={!config || !metric && files.length === 0 || full} onClick={() => void add()}><Plus />Add Chart</Button>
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
      <LeaveDialog unsaved={unsaved} what="the changes to these charts" />
      {editing && <ChartEditor engine={engine} panelId={editing.id} added={editing.added} data={data} files={files} onClose={() => setEditing(undefined)} />}
    </div>
  )
}
