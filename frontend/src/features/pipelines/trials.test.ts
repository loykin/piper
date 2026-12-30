import { describe, expect, it } from 'vitest'
import { templateParams } from './params'
import { editTrial, newTrials, parseTrials, trialParameters, trialsFromJson, trialsFromRuns } from './trials'

const params = templateParams(`spec:
  steps:
    - params: {lr: 0.01, epochs: 5, version: "3"}
    - params: {epochs: 9}
`)

describe('the trials of a sweep', () => {
  it('inherits defaults without copying them into run overrides', () => {
    expect(parseTrials(newTrials().json)).toEqual([{}])
  })

  it('are written from the table in the types of the template, an empty field left out', () => {
    let draft = editTrial(newTrials(), 0, params[0], '0.0')
    draft = editTrial(draft, 0, params[2], '4')
    expect(parseTrials(draft.json)).toEqual([{ lr: 0, version: '4' }])
    expect(draft.runs[0].lr.text).toBe('0.0')
    expect(parseTrials(editTrial(draft, 0, params[0], '').json)).toEqual([{ version: '4' }])
  })

  it('preserves untouched JSON types across edits, adding and removing runs', () => {
    const input = { lr: '3', empty: '', version: 4, flag: false, note: null, opts: { x: [1] } }
    const draft = trialsFromJson(JSON.stringify([input]), newTrials(), params)
    const edited = editTrial(draft, 0, params[1], '7')
    const added = trialsFromRuns([{}, ...edited.runs])
    expect(parseTrials(trialsFromRuns(added.runs.slice(1)).json)).toEqual([{ ...input, epochs: 7 }])
  })

  it('tell a text from the number it looks like, and an empty text from no override', () => {
    const [run] = trialsFromJson('[{"lr": "3", "epochs": 3, "version": "4", "note": "", "mode": "fast"}]', newTrials(), params).runs
    expect(Object.fromEntries(Object.entries(run).map(([name, cell]) => [name, cell.text])))
      .toEqual({ lr: '"3"', epochs: '3', version: '4', note: '""', mode: 'fast' })
    // Typing what a field shows gives the same value.
    expect(parseTrials(editTrial(newTrials(), 0, params[0], '"3"').json)).toEqual([{ lr: '3' }])
  })

  it('are read back from JSON, a name the template lacks as a parameter of its own', () => {
    const draft = trialsFromJson('[{"lr": 0.2, "sizes": [8, 4]}]', newTrials(), params)
    expect(draft).toMatchObject({ runs: [{ lr: { text: '0.2' }, sizes: { text: '[8,4]' } }], error: '' })
    expect(trialParameters(params, draft.runs).map(param => param.name)).toEqual(['lr', 'epochs', 'version', 'sizes'])
    expect(parseTrials(trialsFromRuns(draft.runs).json)).toEqual([{ lr: 0.2, sizes: [8, 4] }])
  })

  it('keep the text and the last runs while the JSON is no list of objects', () => {
    const start = newTrials()
    for (const text of ['[{', '[]', '{"lr": 1}', '[1]']) {
      const draft = trialsFromJson(text, start, params)
      expect(draft).toMatchObject({ json: text, runs: start.runs })
      expect(draft.error).not.toBe('')
    }
  })
})
