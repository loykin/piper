import { describe, expect, it } from 'vitest'
import { readPageFile, writePageFile } from './pageFile'
import type { ExperimentChart } from './types'

const charts: ExperimentChart[] = [
  { id: 'a', type: 'bars', y: ['metric:fit/loss'], goal: 'lowest', layout: { x: 0, y: 0, w: 6, h: 11 } },
  { id: 'b', type: 'stacked', file: 'fit/out/by class.csv', x: 'column:종류', y: ['column:수'], series: 'column:점수', layout: { x: 6, y: 0, w: 6, h: 11 } },
]

describe('the page of an experiment as a file', () => {
  it('comes back as it was', () => {
    expect(readPageFile(writePageFile('성적표', { description: '왜\n했나', charts }))).toEqual({ description: '왜\n했나', charts })
    expect(readPageFile(writePageFile('e', { charts }))).toEqual({ description: undefined, charts })
  })

  it('says what is wrong with another file', () => {
    const file = (page: object) => JSON.stringify({ version: 1, charts, ...page })
    for (const [text, problem] of [
      ['{', 'not JSON'],
      ['[]', 'expected object'],
      [file({ version: 2 }), 'version: must be 1'],
      [file({ charts: undefined }), 'charts: '],
      [file({ charts: [charts[0], charts[0]] }), 'charts: have an id twice'],
      [file({ charts: [{ ...charts[0], type: 'heatmap' }] }), 'charts.0.type: '],
      [file({ charts: [{ ...charts[0], y: [] }] }), 'charts.0.y: must name what to draw'],
      [file({ charts: [{ ...charts[0], layout: { x: 7, y: 0, w: 6, h: 1 } }] }), 'inside 12 columns'],
    ]) expect(() => readPageFile(text), text).toThrow(problem)
  })
})
