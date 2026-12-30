import { describe, expect, it } from 'vitest'
import { barValues, curves, firstRuns, guessGoal, metricFields, parameterAxes, rankRuns, runInputs, scatterPoints } from './chart'
import { parameterFields } from './comparison'

const run = (id: string, effective: Record<string, unknown>) => ({ id, step_inputs: { fit: { defaults: {}, effective } } })
const runs = [
  run('a', { lr: 0.1, epochs: 5, mode: 'fast', size: 1 }),
  run('b', { lr: 0.2, epochs: 5, mode: 'slow', size: '2' }),
  run('failed', { lr: 0.3, epochs: 5, mode: 'fast', size: 3 }),
]
const metrics = { a: { fit: { score: 0, loss: 2 } }, b: { fit: { score: -4 } }, failed: {} }
const [loss, score] = metricFields(metrics)

describe('experiment charts', () => {
  it('offers every metric, and the parameters that vary as numbers', () => {
    expect([loss.id, score.id]).toEqual(['metric:fit/loss', 'metric:fit/score'])
    expect(parameterAxes(runs).map(field => field.id)).toEqual(['param:fit/lr', 'param:fit/size'])
    expect(parameterAxes([{ id: 'old' }])).toEqual([])
  })

  it('keeps zero as a value and a missing metric as none', () => {
    expect(barValues(runs, score)).toEqual({ relative: false, values: [0, -4, null] })
    expect(scatterPoints(runs, parameterAxes(runs)[0], score).map(({ run, x, y }) => [run.id, x, y])).toEqual([['a', 0.1, 0], ['b', 0.2, -4]])
    // A text is not a number, even one that looks like it.
    expect(scatterPoints(runs, parameterAxes(runs)[1], score).map(point => point.run.id)).toEqual(['a'])
  })

  it('takes the difference from a baseline only when that has the metric', () => {
    expect(barValues(runs, score, 'b')).toEqual({ relative: true, values: [4, 0, null] })
    expect(barValues(runs, loss, 'b')).toEqual({ relative: false, values: [2, null, null] })
    expect(barValues(runs, score, 'gone').relative).toBe(false)
  })

  it('ranks runs by the good end of a metric, those without it last', () => {
    expect(rankRuns(runs, score, 'highest').map(run => run.id)).toEqual(['a', 'b', 'failed'])
    expect(rankRuns(runs, score, 'lowest').map(run => run.id)).toEqual(['b', 'a', 'failed'])
    expect(firstRuns(runs, 2).map(run => run.id)).toEqual(['a', 'b'])
    expect(firstRuns(runs, 2, 'b').map(run => run.id)).toEqual(['a', 'b'])
    expect(firstRuns(runs, 2, 'failed').map(run => run.id)).toEqual(['a', 'failed'])
  })

  it('guesses from its name which end of a metric is good', () => {
    const goal = (key: string) => guessGoal(metricFields({ a: { loss: { [key]: 1 } } })[0])
    for (const key of ['loss', 'val_loss', 'valLoss', 'RMSE', 'test-error', 'logloss']) expect([key, goal(key)]).toEqual([key, 'lowest'])
    for (const key of ['accuracy', 'f1', 'score', 'auc', 'terror']) expect([key, goal(key)]).toEqual([key, 'highest'])
  })

  it('draws a curve for a metric recorded more than once, in the order recorded', () => {
    const point = (key: string, value: number) => ({ step_name: 'fit', key, value })
    expect(curves({ a: [point('loss', 2), point('size', 9), point('loss', 1)], b: [point('loss', 3)], failed: [] })).toEqual([
      { id: 'metric:fit/loss', label: 'fit/loss', values: { a: [2, 1], b: [3] } },
    ])
  })

  it('names what a run was given', () => {
    expect(runInputs(runs[1], parameterFields(runs, true))).toEqual([['fit/lr', '0.2'], ['fit/mode', '"slow"'], ['fit/size', '"2"']])
  })
})
