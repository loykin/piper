import { describe, expect, it } from 'vitest'
import { parseTable, previewKind } from './filePreview'

describe('previewKind', () => {
  it('tells how to show a file from its name', () => {
    expect(previewKind('plots/Loss.PNG')).toBe('image')
    expect(previewKind('report.html')).toBe('html')
    expect(previewKind('scores.csv')).toBe('table')
    expect(previewKind('executed.ipynb')).toBe('notebook')
    expect(previewKind('metrics.json')).toBe('text')
    expect(previewKind('README')).toBe('text')
  })
})

describe('parseTable', () => {
  it('reads quoted fields, empty fields and both line ends', () => {
    expect(parseTable('name,note\r\n"a, b","say ""hi""\nthere"\nc,\n', ',')).toEqual([
      ['name', 'note'], ['a, b', 'say "hi"\nthere'], ['c', ''],
    ])
    expect(parseTable('a\tb\n1\t2', '\t')).toEqual([['a', 'b'], ['1', '2']])
  })
})
