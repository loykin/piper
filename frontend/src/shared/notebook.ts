// Reads a Jupyter notebook file (nbformat 4) into what its preview shows.

export type NotebookOutput =
  | { kind: 'text' | 'error' | 'html' | 'markdown'; text: string }
  | { kind: 'image'; src: string }

export interface NotebookCell {
  type: 'markdown' | 'code' | 'raw'
  source: string
  tags: string[]
  /** The number Jupyter gave the cell when it ran, if it did. */
  count?: number
  outputs: NotebookOutput[]
  /** Pictures pasted into a markdown cell, as data URLs by name. */
  attachments: Record<string, string>
}

type Json = Record<string, unknown>

const IMAGES = ['image/png', 'image/jpeg', 'image/gif', 'image/svg+xml']

const isObject = (value: unknown): value is Json => typeof value === 'object' && value !== null && !Array.isArray(value)
const objects = (value: unknown) => Array.isArray(value) ? value.filter(isObject) : []

/** The file stores a text as one string or as its lines. */
function joined(value: unknown): string {
  return Array.isArray(value) ? value.join('') : typeof value === 'string' ? value : ''
}

/** What a terminal would show: no color codes, and a progress bar's last state only. */
export function terminalText(text: string): string {
  // By line and without a pattern for the returns: one took minutes on a long line.
  // eslint-disable-next-line no-control-regex
  return text.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '').split('\n').map(line => {
    let end = line.length
    while (line[end - 1] === '\r') end -= 1
    return line.slice(0, end).slice(line.slice(0, end).lastIndexOf('\r') + 1)
  }).join('\n')
}

/** The first image of a set of representations of one thing. */
function image(data: Json): string | undefined {
  const type = IMAGES.find(type => joined(data[type]))
  if (!type) return undefined
  const body = joined(data[type])
  return type === 'image/svg+xml'
    ? `data:${type};charset=utf-8,${encodeURIComponent(body)}`
    : `data:${type};base64,${body.replace(/\s/g, '')}`
}

function output(raw: Json): NotebookOutput[] {
  if (raw.output_type === 'stream') return [{ kind: 'text', text: terminalText(joined(raw.text)) }]
  if (raw.output_type === 'error') {
    return [{ kind: 'error', text: terminalText(entries(raw.traceback) || `${joined(raw.ename)}: ${joined(raw.evalue)}`) }]
  }
  if (!isObject(raw.data)) return []
  const src = image(raw.data)
  if (src) return [{ kind: 'image', src }]
  for (const [type, kind] of [['text/html', 'html'], ['text/markdown', 'markdown'], ['text/plain', 'text']] as const) {
    const text = joined(raw.data[type])
    if (text) return [{ kind, text: kind === 'text' ? terminalText(text) : text }]
  }
  return []
}

/** Text written in pieces is one text: a progress bar writes over its own line in the next piece. */
function mergeStreams(outputs: Json[]): Json[] {
  const merged: Json[] = []
  for (const raw of outputs) {
    const last = merged.at(-1)
    if (raw.output_type === 'stream' && last?.output_type === 'stream' && last.name === raw.name) {
      merged[merged.length - 1] = { ...last, text: joined(last.text) + joined(raw.text) }
    } else merged.push(raw)
  }
  return merged
}

/** A traceback is a list of entries, not of lines that end themselves. */
function entries(value: unknown): string {
  return Array.isArray(value) ? value.join('\n') : ''
}

/** The cells of a notebook file; throws when the text is none. */
export function parseNotebook(text: string): NotebookCell[] {
  let file: unknown
  try { file = JSON.parse(text) } catch { throw new Error('This file is not a readable notebook — download it instead.') }
  if (!isObject(file) || !Array.isArray(file.cells)) {
    throw new Error('This notebook has no cells in the current format (nbformat 4) — download it instead.')
  }
  return objects(file.cells).map(cell => {
    const metadata = isObject(cell.metadata) ? cell.metadata : {}
    const attachments = isObject(cell.attachments) ? cell.attachments : {}
    return {
      type: cell.cell_type === 'markdown' || cell.cell_type === 'code' ? cell.cell_type : 'raw',
      source: joined(cell.source),
      tags: Array.isArray(metadata.tags) ? metadata.tags.filter(tag => typeof tag === 'string') : [],
      count: typeof cell.execution_count === 'number' ? cell.execution_count : undefined,
      outputs: mergeStreams(objects(cell.outputs)).flatMap(output),
      attachments: Object.fromEntries(Object.entries(attachments).flatMap(([name, data]) => {
        const src = isObject(data) ? image(data) : undefined
        return src ? [[name, src]] : []
      })),
    }
  })
}
