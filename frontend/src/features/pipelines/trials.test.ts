import { describe, expect, it } from 'vitest'
import { templateParams } from './params'
import { newTrials, parseTrials, trialColumns, trialsFromJson, trialsFromRows } from './trials'

const params = templateParams(`spec:
  steps:
    - params: {lr: 0.01, epochs: 5, version: "3"}
    - params: {epochs: 9}
`)

describe('the trials of a sweep', () => {
  it('start as one run with the values of the template, without one its tasks disagree on', () => {
    expect(newTrials(params).json).toBe('[\n  {"lr": 0.01, "version": "3"}\n]')
  })

  it('are written from the table in the types of the template, an empty field left out', () => {
    const draft = trialsFromRows(params, [{ lr: '0.1', epochs: '', version: '4' }, { lr: '0.0' }])
    expect(parseTrials(draft.json)).toEqual([{ lr: 0.1, version: '4' }, { lr: 0 }])
    // The field keeps what is being typed.
    expect(draft.rows[1].lr).toBe('0.0')
  })

  it('are read back from JSON, a name the template lacks as a column of its own', () => {
    const draft = trialsFromJson('[{"lr": 0.2, "sizes": [8, 4]}]', newTrials(params))
    expect(draft).toMatchObject({ rows: [{ lr: '0.2', sizes: '[8,4]' }], error: '' })
    expect(trialColumns(params, draft.rows).map(column => column.name)).toEqual(['lr', 'epochs', 'version', 'sizes'])
    expect(parseTrials(trialsFromRows(params, draft.rows).json)).toEqual([{ lr: 0.2, sizes: [8, 4] }])
  })

  it('keep the text and the last rows while the JSON is no list of objects', () => {
    const start = newTrials(params)
    for (const text of ['[{', '[]', '{"lr": 1}', '[1]']) {
      const draft = trialsFromJson(text, start)
      expect(draft).toMatchObject({ json: text, rows: start.rows })
      expect(draft.error).not.toBe('')
    }
  })
})
