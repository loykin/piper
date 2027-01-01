import { describe, expect, it } from 'vitest'
import { commonFiles, isOutputFile, matchRows, pieProblem, tableBars, tableHistogram, tableLines, tablePies } from './tables'
import type { RunTable, RunTableColumn } from './types'

type Row = RunTable['rows'][number]
const table = (columns: Record<string, RunTableColumn['type']>, ...rows: Row[]): RunTable =>
  ({ path: 'fit/out/a.csv', columns: Object.entries(columns).map(([name, type]) => ({ name, type })), rows })
const file = 'fit/out/a.csv'
const classes = { class: 'text', kind: 'text', count: 'number' } as const

describe('table charts', () => {
  it('draws the same categories, series and range for every run, and says what one lacks', () => {
    const tables = [
      { run: 'a', table: table(classes, ['cat', 'ok', 2], ['cat', 'bad', 3], ['dog', 'ok', null]) },
      { run: 'b', table: table(classes, ['owl', 'ok', 7]) },
      { run: 'c', table: table({ class: 'text', kind: 'text' }, ['cat', 'ok']) },
      { run: 'd', table: table(classes, ['cat', 'ok', 1], ['cat', 'ok', 1]) },
    ]
    const bars = tableBars(tables, { file, x: 'column:class', y: ['column:count'], series: 'column:kind' }, true)
    expect(bars.categories).toEqual(['cat', 'dog', 'owl'])
    expect(bars.series.map(({ id }) => id)).toEqual(['ok', 'bad'])
    expect(bars.max).toBe(7)
    expect(bars.parts[0].value).toEqual({ values: { ok: [2, null, null], bad: [3, null, null] } })
    expect(bars.parts[2].problem).toBe('The table has no column count.')
    expect(bars.parts[3].problem).toContain('Several rows have cat and ok. Group them')
    expect(tableBars(tables, { file, x: 'column:class', y: ['column:kind'] }, true).parts[0].problem).toContain('not a number')
  })

  it('draws at most as many series as people tell apart', () => {
    const many = table(classes, ...Array.from({ length: 11 }, (_, i): Row => ['cat', `k${i}`, 1]))
    expect(tableBars([{ run: 'a', table: many }], { file, x: 'column:class', y: ['column:count'], series: 'column:kind' }, false).problem).toContain('kind has 11 values')
  })

  it('refuses a column of unique values before it makes a place for each pair', () => {
    const rows = Array.from({ length: 20_000 }, (_, i): Row => [i, `k${i}`, 1])
    const unique = [{ run: 'a', table: table({ class: 'number', kind: 'text', count: 'number' }, ...rows) }]
    const spec = { file, x: 'column:class', y: ['column:count'], series: 'column:kind' }
    expect(tableBars(unique, spec, true).problem).toContain('kind has 20000 values')
    expect(tableLines(unique, spec).problem).toContain('kind has 20000 values')
  })

  it('reads times as the clock of the file, on one axis', () => {
    const days = { day: 'time', value: 'number' } as const
    const lines = tableLines([
      { run: 'a', table: table(days, ['2026-01-02T03:00:00+09:00', 2], ['2026-01-01T03:00:00+09:00', null]) },
      { run: 'b', table: table(days, ['2026-01-03T03:00:00+09:00', 5]) },
      { run: 'c', table: table(days, ['2026-01-03T03:00:00Z', 5]) },
      { run: 'd', table: table({ day: 'number', value: 'number' }, [1, 5]) },
    ], { file, x: 'column:day', y: ['column:value'] })
    expect(lines.xs.map(x => new Date(x * 1000).getHours())).toEqual([3, 3, 3])
    // An empty cell is a gap; the time of another run is none.
    expect(lines.parts[0].value).toEqual({ 'column:value': [null, 2, undefined] })
    expect([lines.zone, lines.min, lines.max]).toEqual(['+09:00', 2, 5])
    expect(lines.parts[2].problem).toContain('another time zone')
    expect(lines.parts[3].problem).toContain('is a number here')
  })

  it('counts in the same bins, as shares when the runs have different numbers of rows', () => {
    const of = (...values: (number | null)[]) => table({ v: 'number' }, ...values.map((value): Row => [value]))
    const whole = tableHistogram([{ run: 'a', table: of(1, 1, 5) }, { run: 'b', table: of(3, null) }], { file, y: ['column:v'] })
    expect(whole).toMatchObject({ edges: [1, 2, 3, 4, 5, 6], shares: true, max: 1 })
    expect(whole.parts[0].value).toEqual({ counts: [2, 0, 0, 0, 1], total: 3 })
    const fine = tableHistogram([{ run: 'a', table: of(0, 0.5, 1) }], { file, y: ['column:v'] })
    expect(fine.edges).toHaveLength(21)
    expect(fine.parts[0].value?.counts[19]).toBe(1)
    expect(tableHistogram([{ run: 'a', table: of(0.5, 0.5) }], { file, y: ['column:v'] }).parts[0].value?.counts[0]).toBe(2)
    expect(tableHistogram([{ run: 'a', table: of() }], { file, y: ['column:v'] }).parts[0].problem).toContain('no value')
  })

  it('draws no pie that would lie', () => {
    const pies = tablePies([{ run: 'a', table: table(classes, ['cat', '', 2], ['dog', '', -1]) }, { run: 'b', table: table(classes, ['cat', '', 2]) }], { file, x: 'column:class', y: ['column:count'] })
    expect(pies[0].problem).toContain('dog is below zero')
    expect(pies[1].value).toEqual([{ id: 'cat', label: 'cat', value: 2 }])
    expect(pieProblem([])).toBeDefined()
    const [gap] = tablePies([{ run: 'a', table: table(classes, ['cat', '', 50], ['dog', '', 30], ['owl', '', null]) }], { file, x: 'column:class', y: ['column:count'] })
    expect(gap.problem).toContain('No value for owl')
  })

  it('matches rows by what is no number, where that names one row', () => {
    const own = table(classes, ['cat', 'ok', 2], ['dog', 'ok', 1], ['dog', 'ok', 4], ['owl', 'ok', 3])
    const baseline = table(classes, ['dog', 'ok', 9], ['cat', 'ok', 5])
    expect(matchRows(own, baseline)).toEqual([['cat', 'ok', 5], undefined, undefined, undefined])
    expect(matchRows(table({ v: 'number' }, [1]), table({ v: 'number' }, [1]))).toEqual([undefined])
  })

  it('lists the files most runs have first', () => {
    const run = (...paths: string[]) => [{ step: 'fit', artifacts: [{ name: 'out', files: paths.map(path => ({ path, size: 1, modified_at: '' })) }] }]
    expect(commonFiles([run('a.csv', 'w.bin'), run('b.csv', 'a.csv')], path => path.endsWith('.csv')))
      .toEqual([{ path: 'fit/out/a.csv', runs: 2 }, { path: 'fit/out/b.csv', runs: 1 }])
  })

  it('puts side by side what a run can show in a small place', () => {
    const paths = ['fit/out/a.csv', 'fit/out/plot.PNG', 'fit/out/plot.svg', 'fit/out/notes.md', 'fit/out/run.ipynb', 'fit/out/report.html', 'fit/out/w.bin']
    expect(paths.filter(isOutputFile)).toEqual(paths.slice(0, 5))
  })
})
