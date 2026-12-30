import { describe, expect, it } from 'vitest'
import { parseNotebook, terminalText } from './notebook'

const notebook = (cells: unknown[]) => JSON.stringify({ nbformat: 4, cells })
const outputs = (...raw: unknown[]) => parseNotebook(notebook([{ cell_type: 'code', source: '', outputs: raw }]))[0].outputs

describe('parseNotebook', () => {
  it('reads sources stored as one string or as lines, with tags and run numbers', () => {
    const cells = parseNotebook(notebook([
      { cell_type: 'markdown', source: ['# Title\n', 'text'], metadata: {} },
      { cell_type: 'code', source: 'x = 1', execution_count: 3, metadata: { tags: ['parameters'] }, outputs: [] },
      { cell_type: 'raw', source: 'as is' },
    ]))
    expect(cells.map(({ type, source, tags, count }) => [type, source, tags, count])).toEqual([
      ['markdown', '# Title\ntext', [], undefined], ['code', 'x = 1', ['parameters'], 3], ['raw', 'as is', [], undefined],
    ])
  })

  it('shows the richest representation it can draw', () => {
    expect(outputs(
      { output_type: 'display_data', data: { 'text/plain': '<Figure>', 'image/png': 'aGk=\n' } },
      { output_type: 'execute_result', data: { 'text/plain': 'a b', 'text/html': ['<table>', '</table>'] } },
      { output_type: 'display_data', data: { 'application/vnd.widget+json': {}, 'text/plain': 'Slider()' } },
      { output_type: 'display_data', data: { 'image/svg+xml': '<svg/>' } },
      { output_type: 'display_data', data: { 'application/x-unknown': {} } },
      { output_type: 'stream', name: 'stdout', text: ['1\n', '2\n'] },
      { output_type: 'error', ename: 'E', evalue: 'v', traceback: ['\x1b[0;31mE\x1b[0m', 'E: v'] },
    )).toEqual([
      { kind: 'image', src: 'data:image/png;base64,aGk=' },
      { kind: 'html', text: '<table></table>' },
      { kind: 'text', text: 'Slider()' },
      { kind: 'image', src: 'data:image/svg+xml;charset=utf-8,%3Csvg%2F%3E' },
      { kind: 'text', text: '1\n2\n' },
      { kind: 'error', text: 'E\nE: v' },
    ])
  })

  it('joins what a cell wrote in pieces, apart for each stream', () => {
    const stream = (name: string, text: string) => ({ output_type: 'stream', name, text })
    expect(outputs(stream('stderr', '\r  0%'), stream('stderr', '\r100%'), stream('stdout', 'a\n'), stream('stdout', 'b\n')))
      .toEqual([{ kind: 'text', text: '100%' }, { kind: 'text', text: 'a\nb\n' }])
  })

  it('reads pictures pasted into a text cell', () => {
    const [cell] = parseNotebook(notebook([{ cell_type: 'markdown', source: '![](attachment:a.png)', attachments: { 'a.png': { 'image/png': 'aGk=' } } }]))
    expect(cell.attachments).toEqual({ 'a.png': 'data:image/png;base64,aGk=' })
  })

  it('refuses what is no notebook', () => {
    for (const text of ['{', '[]', 'null', '{"worksheets": []}']) expect(() => parseNotebook(text)).toThrow('download it instead')
  })
})

describe('terminalText', () => {
  it('keeps the last state of a progress bar and both line ends', () => {
    expect(terminalText('0%\r50%\r100%\ndone\r\nnext')).toBe('100%\ndone\nnext')
    expect(terminalText('0%\r100%\r')).toBe('100%')
    expect(terminalText('\r\r\n\r')).toBe('\n')
  })

  it('reads a long line at once', () => {
    const line = '[0.123, '.repeat(500_000)
    const started = performance.now()
    expect(terminalText(line)).toBe(line)
    expect(terminalText('\r'.repeat(1_000_000) + 'x')).toBe('x')
    expect(performance.now() - started).toBeLessThan(2000)
  })
})
