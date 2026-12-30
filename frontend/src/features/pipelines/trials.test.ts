import { describe, expect, it } from 'vitest'
import { parse as parseYAML } from 'yaml'
import openapi from '../../../../docs/reference/openapi.yaml?raw'
import { templateParams } from './params'
import {
  blankRun, combinationCount, combinations, editTrial, listValues, MAX_SWEEP_RUNS, newTrials, parseTrials, renameTrial, trialParameters,
  trialsFromJson, trialsFromRuns,
} from './trials'

const params = templateParams(`spec:
  steps:
    - params: {lr: 0.01, epochs: 5, version: "3"}
    - params: {epochs: 9}
`)

describe('the trials of a sweep', () => {
  it('inherits defaults without copying them into run overrides', () => {
    expect(parseTrials(newTrials().json)).toEqual([{ params: {} }])
  })

  it('are written from the table in the types of the template, an empty field left out', () => {
    let draft = editTrial(newTrials(), 0, params[0], '0.0')
    draft = editTrial(draft, 0, params[2], '4')
    expect(parseTrials(draft.json)).toEqual([{ params: { lr: 0, version: '4' } }])
    expect(draft.runs[0].params.lr.text).toBe('0.0')
    expect(parseTrials(editTrial(draft, 0, params[0], '').json)).toEqual([{ params: { version: '4' } }])
  })

  it('preserves untouched JSON types across edits, adding and removing runs', () => {
    const input = { lr: '3', empty: '', version: 4, flag: false, note: null, opts: { x: [1] } }
    const draft = trialsFromJson(JSON.stringify([{ params: input }]), newTrials(), params)
    const edited = editTrial(draft, 0, params[1], '7')
    const added = trialsFromRuns([blankRun, ...edited.runs])
    expect(parseTrials(trialsFromRuns(added.runs.slice(1)).json)).toEqual([{ params: { ...input, epochs: 7 } }])
  })

  it('tell a text from the number it looks like, and an empty text from no override', () => {
    const [run] = trialsFromJson('[{"params": {"lr": "3", "epochs": 3, "version": "4", "note": "", "mode": "fast"}}]', newTrials(), params).runs
    expect(Object.fromEntries(Object.entries(run.params).map(([name, cell]) => [name, cell.text])))
      .toEqual({ lr: '"3"', epochs: '3', version: '4', note: '""', mode: 'fast' })
    // Typing what a field shows gives the same value.
    expect(parseTrials(editTrial(newTrials(), 0, params[0], '"3"').json)).toEqual([{ params: { lr: '3' } }])
  })

  it('are read back from JSON, a name the template lacks as a parameter of its own', () => {
    const draft = trialsFromJson('[{"name": "wide", "params": {"lr": 0.2, "sizes": [8, 4]}}]', newTrials(), params)
    expect(draft).toMatchObject({ runs: [{ name: 'wide', params: { lr: { text: '0.2' }, sizes: { text: '[8,4]' } } }], error: '' })
    expect(trialParameters(params, draft.runs).map(param => param.name)).toEqual(['lr', 'epochs', 'version', 'sizes'])
    expect(parseTrials(trialsFromRuns(draft.runs).json)).toEqual([{ name: 'wide', params: { lr: 0.2, sizes: [8, 4] } }])
  })

  it('keep the text and the last runs while the JSON is no list of objects', () => {
    const start = newTrials()
    for (const text of ['[{', '[]', '{"lr": 1}', '[1]', '[{"lr": 1}]', '[{"params": {}, "lr": 1}]', '[{"name": 1, "params": {}}]']) {
      const draft = trialsFromJson(text, start, params)
      expect(draft).toMatchObject({ json: text, runs: start.runs })
      expect(draft.error).not.toBe('')
    }
  })

  it('keep a name with its run through edits of others', () => {
    const named = renameTrial(trialsFromRuns([blankRun, blankRun]), 1, 'params')
    const edited = editTrial(editTrial(named, 0, params[0], '1'), 1, params[0], '2')
    expect(parseTrials(trialsFromRuns(edited.runs.slice(1)).json)).toEqual([{ name: 'params', params: { lr: 2 } }])
    expect(parseTrials(renameTrial(edited, 1, '').json)[1]).toEqual({ params: { lr: 2 } })
  })

  it('are at most as many as the server starts', () => {
    const spec = parseYAML(openapi)
    expect(spec.components.schemas.SweepRequest.properties.runs.maxItems).toBe(MAX_SWEEP_RUNS)
    const trials = (count: number) => JSON.stringify(Array.from({ length: count }, () => ({ params: {} })))
    expect(parseTrials(trials(MAX_SWEEP_RUNS))).toHaveLength(MAX_SWEEP_RUNS)
    expect(() => parseTrials(trials(MAX_SWEEP_RUNS + 1))).toThrow('at most 100')
  })
})

describe('value lists', () => {
  it('are split at commas into different values, in the types of the template', () => {
    expect(listValues('0.1, 0.10, 1e-3,, true', false)).toEqual([0.1, 0.001, true])
    expect(listValues('[8, 4], [16], {"a": 1}', false)).toEqual([[8, 4], [16], { a: 1 }])
    expect(listValues('adam, sgd, "3"', false)).toEqual(['adam', 'sgd', '3'])
    expect(listValues('3, 4', true)).toEqual(['3', '4'])
    expect(listValues('"a, b", "c"', true)).toEqual(['a, b', 'c'])
    expect(listValues(' , ', false)).toEqual([])
  })

  it('make one run per combination, counted without making them', () => {
    const lists = [{ param: params[0], values: [0.1, 0.2] }, { param: params[2], values: ['3', '4', '5'] }]
    const runs = combinations(lists)
    expect(runs).toHaveLength(combinationCount(lists))
    expect(parseTrials(trialsFromRuns(runs).json).slice(0, 4).map(run => run.params)).toEqual([
      { lr: 0.1, version: '3' }, { lr: 0.1, version: '4' }, { lr: 0.1, version: '5' }, { lr: 0.2, version: '3' }])
    expect(combinationCount([])).toBe(0)
    expect(combinationCount(Array.from({ length: 6 }, () => ({ param: params[0], values: Array(50).fill(0) })))).toBe(50 ** 6)
  })
})
