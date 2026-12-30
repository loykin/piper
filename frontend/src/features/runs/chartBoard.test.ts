import { createDashboardEngine } from '@loykin/dashboardkit'
import { describe, expect, it } from 'vitest'
import { fieldOf } from './chart'
import { boardConfig, chartsOf, chartTitle, defaultCharts, MAX_CHARTS, newPanel, withType } from './chartBoard'

const [loss, score, rate] = ['metric:fit/loss', 'metric:fit/score', 'param:fit/rate'].map(id => fieldOf(id, {}))
const curves = [{ id: loss.id, label: loss.label, points: {} }]
const input = { metrics: [loss, score], curves, parameters: [rate], metric: score, x: loss, y: score, goalOf: () => undefined }

describe('chart board', () => {
  it('starts from the charts the page shows', () => {
    const charts = defaultCharts(input)
    expect(charts.map(chart => chartTitle(chart))).toEqual(['fit/loss', 'fit/score', 'fit/loss over records', 'fit/score by fit/rate', 'fit/score by fit/loss'])
    expect(charts.map(({ layout }) => [layout.x, layout.y])).toEqual([[0, 0], [6, 0], [0, 11], [6, 11], [0, 22]])
    expect(defaultCharts({ ...input, metrics: Array.from({ length: 99 }, () => loss) })).toHaveLength(MAX_CHARTS)
  })

  it('keeps a chart through the dashboard', async () => {
    const charts = defaultCharts(input)
    charts[0] = { ...charts[0], title: 'My loss', goal: 'highest' }
    const engine = createDashboardEngine({ panels: ['bars', 'curve', 'scatter'].map(id => ({ id, name: id, optionsSchema: {} })) })
    await engine.load(boardConfig(charts))
    const wire = (value: unknown) => JSON.parse(JSON.stringify(value))
    expect(wire(chartsOf(engine.getConfig()!))).toEqual(wire(charts))
    expect(newPanel(engine.getConfig()!, { type: 'bars', y: loss.id }).gridPos).toMatchObject({ x: 0, y: 33 })
  })

  it('gives a chart that changed its type an axis of that type', () => {
    const bars = { type: 'bars' as const, y: score.id, goal: 'lowest' as const }
    expect(withType(bars, 'scatter', curves, [rate, loss])).toMatchObject({ y: score.id, x: rate.id, goal: undefined })
    // Score was recorded once, so it has no curve.
    expect(withType(bars, 'curve', curves, [])).toMatchObject({ y: loss.id, x: 'record' })
  })
})
