import { describe, expect, it } from 'vitest'
import { barValues, metricFields, parameterAxes, runInputs, scatterPoints } from './chart'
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

  it('names what a run was given', () => {
    expect(runInputs(runs[1], parameterFields(runs, true))).toEqual([['fit/lr', '0.2'], ['fit/mode', '"slow"'], ['fit/size', '"2"']])
  })
})
