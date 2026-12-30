import { describe, expect, it } from 'vitest'
import { comparisonFields, metricDelta, parameterCell, parameterFields, runLabels, sortByMetric } from './comparison'

const snapshot = (effective: Record<string, unknown>) => ({
  step_inputs: { fit: { defaults: { seed: 0, opts: { a: 1, b: 2 } }, effective } },
})

describe('experiment comparison', () => {
  it('compares typed values and ignores object order and unreadable snapshots', () => {
    const left = snapshot({ opts: { b: 2, a: 1 }, seed: 0, text: '', enabled: false, missing: null })
    const right = snapshot({ opts: { a: 1, b: 2 }, seed: '0', text: '', enabled: false })
    expect(parameterFields([left, right], false).slice(0, 2).map(field => field.key)).toEqual(['missing', 'seed'])
    expect(parameterFields([{}, left, right], true).map(field => field.key)).toEqual(['missing', 'seed'])
    expect(parameterCell(left, { step: 'fit', key: 'opts' }).changed).toBe(false)
    expect(parameterCell(left, { step: 'fit', key: 'missing' })).toMatchObject({ text: 'null', changed: true })
    expect(parameterCell(right, { step: 'fit', key: 'missing' }).text).toBeUndefined()
    expect(parameterFields([{}], true)).toEqual([])
  })

  it('keeps step and key separate even with embedded separators', () => {
    expect(comparisonFields([{ 'fit::a': { b: 1 }, fit: { 'a::b': 2 } }])).toHaveLength(2)
  })

  it('sorts the displayed step values with zero, ties and missing metrics in either direction', () => {
    const runs = ['a', 'b', 'c', 'd', 'e'].map(id => ({ id }))
    const metrics = { a: { fit: { score: 0 } }, b: { fit: { score: 2 } }, c: { test: { score: 7 } }, d: { fit: { score: 2 } } }
    const orderOf = (order: 'asc' | 'desc') =>
      sortByMetric(runs, metrics, { step: 'fit', key: 'score', order }).map(run => run.id)
    expect(orderOf('asc')).toEqual(['a', 'b', 'd', 'c', 'e'])
    expect(orderOf('desc')).toEqual(['d', 'b', 'a', 'e', 'c'])
    expect(runs[0].id).toBe('a')
  })

  it('reports signed differences without inventing a missing measurement', () => {
    expect(metricDelta(0.3, 0.1)).toBe('+0.2')
    expect(metricDelta(0, 0.0000123)).toBe('-0.0000123')
    expect(metricDelta(0, 0)).toBe('0')
    expect(metricDelta(1, undefined)).toBeUndefined()
    expect(metricDelta(undefined, 2)).toBeUndefined()
  })
})

it('runs are called by name, by the end of the ID without one, and by both when a name repeats', () => {
  expect(runLabels([{ id: 'p-11111111', name: 'big' }, { id: 'p-22222222', name: 'big' }, { id: 'p-33333333', name: 'small' }, { id: 'p-44444444' }]))
    .toEqual({ 'p-11111111': 'big (11111111)', 'p-22222222': 'big (22222222)', 'p-33333333': 'small', 'p-44444444': '44444444' })
})
