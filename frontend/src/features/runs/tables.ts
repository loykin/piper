// A table each run kept, turned into what its charts draw. Rows are drawn as
// they are: only a histogram counts.
import { previewKind } from '@/shared/filePreview'
import type { RunTable, RunTableColumn, StepArtifacts } from './types'

export const columnId = (name: string) => `column:${name}`
export const columnName = (id: string) => id.slice(columnId('').length)

/** The most series, slices and categories people tell apart; the server's limit for columns is the same 10. */
export const MAX_SERIES = 10
const MAX_CATEGORIES = 200

/** What one run has: something to draw, or why there is nothing. */
export type RunPart<T> = { run: string; value: T; problem?: undefined } | { run: string; value?: undefined; problem: string }

export interface RunFile<T> { run: string; table: T }

/** Nothing to draw because of what a run has; other runs are drawn. */
class PartProblem extends Error {}

function partsOf<T>(tables: RunFile<RunTable>[], read: (table: RunTable) => T): RunPart<T>[] {
  return tables.map(({ run, table }) => {
    try {
      return { run, value: read(table) }
    } catch (error) {
      if (error instanceof PartProblem) return { run, problem: error.message }
      throw error
    }
  })
}

const valuesOf = <T>(parts: RunPart<T>[]) => parts.flatMap(part => part.value === undefined ? [] : [part.value])

function columnAt(table: RunTable, id: string, types?: RunTableColumn['type'][]): number {
  const name = columnName(id)
  const index = table.columns.findIndex(column => column.name === name)
  if (index < 0) throw new PartProblem(`The table has no column ${name}.`)
  if (types && !types.includes(table.columns[index].type)) {
    throw new PartProblem(`Column ${name} is not ${types.length > 1 ? 'a number or a time' : 'a number'} in every row.`)
  }
  return index
}

const text = (cell: RunTable['rows'][number][number]) => cell === null ? '(empty)' : String(cell)

/** The values of the lists, each once, in the order they first stand in. */
const union = (lists: Iterable<string>[]) => [...new Set(lists.flatMap(list => [...list]))]

/** The names of what is drawn apart: the columns, or the values of the one that splits. */
const seriesOf = (ids: string[], split: boolean) => ids.map(id => ({ id, label: split ? id : columnName(id) }))

/** The value at each x of each series. Two rows for one place are a problem: adding them up would be a guess. */
function readSeries(table: RunTable, x: number, y: string[], series?: string): Map<string, Map<string, number | null>> {
  const ys = y.map(id => columnAt(table, id, ['number']))
  const split = series === undefined ? undefined : columnAt(table, series)
  const lines = new Map<string, Map<string, number | null>>(split === undefined ? y.map(id => [id, new Map()]) : [])
  for (const row of table.rows) {
    const at = text(row[x])
    ys.forEach((column, i) => {
      const id = split === undefined ? y[i] : text(row[split])
      const line = lines.get(id) ?? new Map<string, number | null>()
      if (line.has(at)) {
        throw new PartProblem(`Several rows have ${at}${split === undefined ? '' : ` and ${id}`}. ${series === undefined ? 'Split by another column, or group' : 'Group'} them in the step that writes the table.`)
      }
      lines.set(id, line.set(at, row[column] as number | null))
    })
  }
  return lines
}

export interface TableSpec { file: string; x?: string; y: string[]; series?: string }

export interface Bars {
  parts: RunPart<{ values: Record<string, (number | null)[]> }>[]
  categories: string[]
  series: { id: string; label: string }[]
  min: number
  max: number
  problem?: string
}

/** Bars by category, with the same categories, series and range for every run. */
export function tableBars(tables: RunFile<RunTable>[], { x = '', y, series }: TableSpec, stacked: boolean): Bars {
  const read = partsOf(tables, table => {
    const column = columnAt(table, x)
    return { number: table.columns[column].type === 'number', lines: readSeries(table, column, y, series) }
  })
  const all = valuesOf(read)
  const categories = union(all.flatMap(({ lines }) => [...lines.values()].map(line => line.keys())))
  if (all.every(({ number }) => number)) categories.sort((a, b) => Number(a) - Number(b))
  const ids = union(all.map(({ lines }) => lines.keys()))
  // Said before a place is made for each series in each category: there can be billions.
  const problem = ids.length > MAX_SERIES ? `Column ${columnName(series ?? '')} has ${ids.length} values. A chart tells at most ${MAX_SERIES} apart.`
    : categories.length > MAX_CATEGORIES ? `Column ${columnName(x)} has ${categories.length} values, too many for bars. Draw it as a line or a histogram.` : undefined
  if (problem) return { parts: [], categories: [], series: [], min: 0, max: 0, problem }
  let [min, max] = [0, 0]
  const parts = read.map((part): Bars['parts'][number] => {
    if (part.value === undefined) return part
    const values = Object.fromEntries(ids.map(id => [id, categories.map(category => part.value.lines.get(id)?.get(category) ?? null)]))
    categories.forEach((_, i) => {
      const column = ids.map(id => values[id][i] ?? 0)
      const sum = (sign: number) => column.filter(value => value * sign > 0).reduce((a, b) => a + b, 0)
      max = Math.max(max, ...(stacked ? [sum(1)] : column))
      min = Math.min(min, ...(stacked ? [sum(-1)] : column))
    })
    return { run: part.run, value: { values } }
  })
  return { parts, categories, series: seriesOf(ids, series !== undefined), min, max }
}

const ZONE = /(?:Z|[+-]\d\d:\d\d)$/

/** Seconds at which this browser's clock shows what the cell says, so the axis reads as the file does. */
function clockSeconds(cell: string): number {
  const time = cell.trim().replace(' ', 'T')
  return new Date(time.includes('T') ? time.replace(ZONE, '') : `${time}T00:00`).getTime() / 1000
}

function zoneOf(cell: string): string {
  return cell.includes(':') ? ZONE.exec(cell.trim())?.[0] ?? '' : ''
}

export interface Lines {
  parts: RunPart<Record<string, (number | null | undefined)[]>>[]
  /** Numbers, or seconds of the clock. */
  xs: number[]
  time: boolean
  /** Times without a time of day. */
  days: boolean
  /** The time zone the file names, if any. */
  zone: string
  series: { id: string; label: string }[]
  min: number
  max: number
  problem?: string
}

/** Lines over a time or a number, on the same axes for every run. */
export function tableLines(tables: RunFile<RunTable>[], { x = '', y, series }: TableSpec): Lines {
  let kind: { time: boolean; zone: string } | undefined
  let days = true
  const read = partsOf(tables, table => {
    const column = columnAt(table, x, ['time', 'number'])
    const time = table.columns[column].type === 'time'
    const first = table.rows.find(row => row[column] !== null)
    const own = { time, zone: time && first ? zoneOf(String(first[column])) : '' }
    kind ??= own
    if (own.time !== kind.time) throw new PartProblem(`Column ${columnName(x)} is ${time ? 'a time' : 'a number'} here, which it is not in the first run.`)
    if (own.zone !== kind.zone) throw new PartProblem(`The times are in another time zone than those of the first run.`)
    const lines = readSeries({ ...table, rows: table.rows.filter(row => row[column] !== null) }, column, y, series)
    if (!time || table.rows.some(row => String(row[column]).includes(':'))) days = false
    return new Map([...lines].map(([id, line]) => [id, new Map([...line].map(([at, value]) => [time ? clockSeconds(at) : Number(at), value]))]))
  })
  const all = valuesOf(read)
  const xs = [...new Set(all.flatMap(lines => [...lines.values()].flatMap(line => [...line.keys()])))].sort((a, b) => a - b)
  const ids = union(all.map(lines => lines.keys()))
  const axis = { xs, time: kind?.time ?? false, days: days && !!kind, zone: kind?.zone ?? '' }
  if (ids.length > MAX_SERIES) {
    return { ...axis, parts: [], series: [], min: 0, max: 0, problem: `Column ${columnName(series ?? '')} has ${ids.length} values. A chart tells at most ${MAX_SERIES} apart.` }
  }
  let [min, max] = [Infinity, -Infinity]
  for (const line of all.flatMap(lines => [...lines.values()])) {
    for (const value of line.values()) {
      if (value === null) continue
      min = Math.min(min, value)
      max = Math.max(max, value)
    }
  }
  return {
    // An empty cell, null, breaks the line; an x that only another run has, undefined, does not.
    parts: read.map((part): Lines['parts'][number] => part.value === undefined ? part
      : { run: part.run, value: Object.fromEntries(ids.map(id => [id, xs.map(at => part.value.get(id)?.get(at))])) }),
    ...axis, series: seriesOf(ids, series !== undefined), min, max,
  }
}

export interface Histogram {
  parts: RunPart<{ counts: number[]; total: number }>[]
  /** Where each bin starts, and at last where the last one ends. */
  edges: number[]
  /** The runs have different numbers of values, so their counts do not compare. */
  shares: boolean
  max: number
}

const BINS = 20

/** The values of every run in the same bins. */
export function tableHistogram(tables: RunFile<RunTable>[], { y }: TableSpec): Histogram {
  const read = partsOf(tables, table => {
    const column = columnAt(table, y[0], ['number'])
    return table.rows.flatMap(row => row[column] === null ? [] : [row[column] as number])
  })
  let [min, max, whole] = [Infinity, -Infinity, true]
  for (const values of valuesOf(read)) {
    for (const value of values) {
      min = Math.min(min, value)
      max = Math.max(max, value)
      whole &&= Number.isInteger(value)
    }
  }
  if (min > max) return { parts: read.map(part => part.value ? { run: part.run, problem: `Column ${columnName(y[0])} has no value.` } : part), edges: [], shares: false, max: 0 }
  // Few whole numbers get a bin each: 1 to 5 in 20 bins would leave gaps.
  const bins = whole && max - min < BINS ? max - min + 1 : BINS
  const width = whole && max - min < BINS ? 1 : (max - min) / BINS || 1
  const edges = Array.from({ length: bins + 1 }, (_, i) => min + i * width)
  const parts = read.map((part): Histogram['parts'][number] => {
    if (part.value === undefined) return part
    const counts = Array<number>(bins).fill(0)
    for (const value of part.value) counts[Math.min(bins - 1, Math.floor((value - min) / width))]++
    return { run: part.run, value: { counts, total: part.value.length } }
  })
  const drawn = valuesOf(parts)
  const shares = new Set(drawn.map(({ total }) => total)).size > 1
  return { parts, edges, shares, max: Math.max(0, ...drawn.flatMap(({ counts, total }) => counts.map(count => shares && total ? count / total : count))) }
}

export interface Slice { id: string; label: string; value: number }

/** Parts of a whole. Parts below zero, or too many to tell apart, have no pie. */
export function pieProblem(slices: Slice[]): string | undefined {
  const negative = slices.find(slice => slice.value < 0)
  if (negative) return `${negative.label} is below zero, which is no part of a whole.`
  if (slices.length > MAX_SERIES) return `${slices.length} slices cannot be told apart. Draw them as stacked bars.`
  return slices.some(slice => slice.value > 0) ? undefined : 'There is no value above zero.'
}

export function tablePies(tables: RunFile<RunTable>[], { x = '', y }: TableSpec): RunPart<Slice[]>[] {
  return partsOf(tables, table => {
    const [line] = readSeries(table, columnAt(table, x), y).values()
    const slices = [...line].map(([label, value]): Slice => {
      if (value === null) throw new PartProblem(`No value for ${label}, so the shares of the others are not known.`)
      return { id: label, label, value }
    })
    const problem = pieProblem(slices)
    if (problem) throw new PartProblem(problem)
    return slices
  })
}

/** What the pies of several runs show, each once. */
export function sliceSeries(parts: RunPart<Slice[]>[]): { id: string; label: string }[] {
  const byId = new Map(parts.flatMap(part => part.value ?? []).map(({ id, label }) => [id, label]))
  return [...byId].map(([id, label]) => ({ id, label }))
}

/** What has a name and a color in a chart of a file. */
export function drawnSeries(type: string, tables: RunFile<RunTable>[], spec: TableSpec): { id: string; label: string }[] {
  if (type === 'pie') return sliceSeries(tablePies(tables, spec))
  if (type === 'stacked' || type === 'grouped') return tableBars(tables, spec, type === 'stacked').series
  // One column makes a line per run, and a run has the same color in every chart.
  return type === 'line' && (spec.series || spec.y.length > 1) ? tableLines(tables, spec).series : []
}

/** The columns a table chart shows of one run: all, or those chosen. */
export function tableCells(tables: RunFile<RunTable>[], { y }: TableSpec): RunPart<{ table: RunTable; shown: number[] }>[] {
  return partsOf(tables, table => ({ table, shown: y.length > 0 ? y.map(id => columnAt(table, id)) : table.columns.map((_, i) => i) }))
}

/** For each row the one of `baseline` whose cells that are no numbers are the same, where just one is. */
export function matchRows(table: RunTable, baseline: RunTable): (RunTable['rows'][number] | undefined)[] {
  const keys = table.columns.flatMap(({ name, type }) => type === 'number' ? [] : [name])
  const keyOf = ({ columns, rows }: RunTable) => {
    const at = keys.map(name => columns.findIndex(column => column.name === name))
    return at.length === 0 || at.includes(-1) ? undefined : rows.map(row => JSON.stringify(at.map(i => row[i])))
  }
  const [own, other] = [keyOf(table), keyOf(baseline)]
  const once = (list: string[]) => {
    const seen = new Map<string, number>()
    for (const key of list) seen.set(key, (seen.get(key) ?? 0) + 1)
    return (key: string) => seen.get(key) === 1
  }
  if (!own || !other) return table.rows.map(() => undefined)
  const [single, singleThere] = [once(own), once(other)]
  const rows = new Map(other.map((key, i) => [key, baseline.rows[i]]))
  return own.map(key => single(key) && singleThere(key) ? rows.get(key) : undefined)
}

/** The files the runs kept that `matches` takes, as step/artifact/path, with how many runs have each. */
export function commonFiles(lists: StepArtifacts[][], matches: (path: string) => boolean): { path: string; runs: number }[] {
  const counts = new Map<string, number>()
  for (const path of lists.flatMap(steps => steps.flatMap(({ step, artifacts }) => (artifacts ?? [])
    .flatMap(({ name, files }) => (files ?? []).map(file => `${step}/${name}/${file.path}`))))) {
    if (matches(path)) counts.set(path, (counts.get(path) ?? 0) + 1)
  }
  return [...counts].map(([path, runs]) => ({ path, runs })).sort((a, b) => b.runs - a.runs || a.path.localeCompare(b.path))
}

export const isTableFile = (path: string) => /\.[ct]sv$/i.test(path)
/** What stands side by side as it is; the server takes the same. A report page is too large for that. */
export const isOutputFile = (path: string) => isTableFile(path) || ['image', 'markdown', 'notebook'].includes(previewKind(path))

/** The columns of the tables, each once, as the first table that has it says. */
export function commonColumns(tables: RunTable[]): RunTableColumn[] {
  const byName = new Map<string, RunTableColumn>()
  for (const column of tables.flatMap(table => table.columns)) {
    if (!byName.has(column.name)) byName.set(column.name, column)
  }
  return [...byName.values()]
}
