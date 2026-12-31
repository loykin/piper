import { createDashboardEngine } from '@loykin/dashboardkit'
import { describe, expect, it } from 'vitest'
import { metricCatalog } from './chart'
import { boardConfig, chartsOf, chartTitle, defaultCharts, MAX_CHARTS, newPanel, tableTypes, withTableType, withType } from './chartBoard'

const { fieldOf } = metricCatalog({ a: { fit: { loss: 1, score: 1 }, test: { score: 1 } } })
const [loss, score, rate] = ['metric:fit/loss', 'metric:fit/score', 'param:fit/rate'].map(fieldOf)
const curves = [{ id: loss.id, label: loss.label, points: {} }]
const input = { metrics: [loss, score], curves, parameters: [rate], metric: score, x: loss, y: score, goalOf: () => undefined }

describe('chart board', () => {
  it('starts from the charts the page shows', () => {
    const charts = defaultCharts(input)
    expect(charts.map(chart => chartTitle(chart, fieldOf))).toEqual(['fit/loss', 'fit/score', 'fit/loss over records', 'fit/score by fit/rate', 'fit/score by fit/loss'])
    expect(charts.map(({ layout }) => [layout.x, layout.y])).toEqual([[0, 0], [6, 0], [0, 11], [6, 11], [0, 22]])
    expect(defaultCharts({ ...input, metrics: Array.from({ length: 99 }, () => loss) })).toHaveLength(MAX_CHARTS)
  })

  it('keeps a chart through the dashboard', async () => {
    const charts = defaultCharts(input)
    charts[0] = { ...charts[0], title: 'My loss', goal: 'highest' }
    charts[1] = { ...charts[1], type: 'stacked', y: [score.id, loss.id] }
    const engine = createDashboardEngine({ panels: ['bars', 'curve', 'scatter', 'stacked'].map(id => ({ id, name: id, optionsSchema: {} })) })
    await engine.load(boardConfig(charts))
    const wire = (value: unknown) => JSON.parse(JSON.stringify(value))
    expect(wire(chartsOf(engine.getConfig()!))).toEqual(wire(charts))
    expect(newPanel(engine.getConfig()!, { type: 'bars', y: [loss.id] }).gridPos).toMatchObject({ x: 0, y: 33 })
  })

  it('gives a chart that changed its type an axis of that type', () => {
    const bars = { type: 'bars' as const, y: [score.id], goal: 'lowest' as const }
    expect(withType(bars, 'scatter', curves, [rate, loss])).toMatchObject({ y: [score.id], x: rate.id, goal: undefined })
    // Score was recorded once, so it has no curve.
    expect(withType(bars, 'curve', curves, [])).toMatchObject({ y: [loss.id], x: 'record' })
    const stacked = withType({ ...bars, y: [score.id, loss.id] }, 'stacked', curves, [])
    expect(stacked).toMatchObject({ y: [score.id, loss.id], x: undefined, goal: undefined })
    expect(withType(stacked, 'bars', curves, []).y).toEqual([score.id])
    expect(chartTitle(stacked, fieldOf)).toBe('fit/score, fit/loss')
  })

  it('offers for a file what its columns can draw', () => {
    const [index, day, kind, count] = [
      { name: 'column 1', type: 'number' as const }, { name: 'day', type: 'time' as const }, { name: 'kind', type: 'text' as const }, { name: 'count', type: 'number' as const },
    ]
    expect(tableTypes([kind])).toEqual(['table'])
    expect(tableTypes([count])).toEqual(['histogram', 'table'])
    expect(tableTypes([kind, count])).toEqual(['stacked', 'grouped', 'histogram', 'pie', 'table'])
    expect(tableTypes([index, day, kind, count])).toContain('line')
    const table = { type: 'table' as const, file: 'fit/out/a.csv', y: [] }
    const all = [index, day, kind, count]
    const line = withTableType(table, 'line', all)
    expect(line).toEqual({ type: 'line', title: undefined, file: table.file, x: 'column:day', y: ['column:count'] })
    expect(withTableType(line, 'histogram', all)).toMatchObject({ y: ['column:count'] })
    expect(withTableType(line, 'histogram', all).x).toBeUndefined()
    expect(withTableType(table, 'line', [index, count])).toMatchObject({ x: 'column:column 1', y: ['column:count'] })
    expect(withTableType(table, 'stacked', [count, kind])).toMatchObject({ x: 'column:kind', y: ['column:count'] })
    expect(chartTitle({ ...line, series: 'column:kind' }, fieldOf)).toBe('count by day and kind (a.csv)')
  })
})
