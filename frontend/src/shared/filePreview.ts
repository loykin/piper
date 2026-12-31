import { api } from '@/lib/api'
import { fmtBytes } from '@/lib/format'

export type PreviewKind = 'image' | 'html' | 'table' | 'notebook' | 'markdown' | 'text'

const IMAGE_TYPES: Record<string, string> = {
  png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', svg: 'image/svg+xml',
}

function extension(path: string): string {
  return path.slice(path.lastIndexOf('.') + 1).toLowerCase()
}

/** The image type of a file's name, or undefined when it is no image. */
export function imageType(path: string): string | undefined {
  return IMAGE_TYPES[extension(path)]
}

/** How a file is shown, by its name. */
export function previewKind(path: string): PreviewKind {
  if (imageType(path)) return 'image'
  switch (extension(path)) {
    case 'html': case 'htm': return 'html'
    case 'csv': case 'tsv': return 'table'
    case 'ipynb': return 'notebook'
    case 'md': return 'markdown'
    default: return 'text'
  }
}

/** Whether a file is a log that TensorBoard reads, by the name its writers give it. */
export function isTensorBoardLog(path: string): boolean {
  return path.slice(path.lastIndexOf('/') + 1).startsWith('events.out.tfevents.')
}

/** The rows of a CSV or TSV text (RFC 4180: a quoted field may hold the
 *  separator, a line break, and a quote written twice). */
export function parseTable(text: string, separator: ',' | '\t'): string[][] {
  const rows: string[][] = []
  let row: string[] = []
  let field = ''
  let quoted = false
  const endRow = () => {
    row.push(field)
    if (row.length > 1 || field) rows.push(row)
    row = []
    field = ''
  }
  for (let i = 0; i < text.length; i++) {
    const char = text[i]
    if (quoted) {
      if (char !== '"') field += char
      else if (text[i + 1] === '"') { field += '"'; i++ }
      else quoted = false
    } else if (char === '"' && field === '') quoted = true
    else if (char === separator) { row.push(field); field = '' }
    else if (char === '\n') endRow()
    else if (char !== '\r') field += char
  }
  endRow()
  return rows
}

const TEXT_LIMIT = 128 * 1024
/** Reports and notebooks carry their pictures in the file itself. */
const MEDIA_LIMIT = 10 * 1024 * 1024

/** A stored file to show: its download URL, its size, and its path as the title. */
export interface PreviewFile {
  title: string
  url: string
  size: number
  /** When it was written, where the same file may be written again. */
  modified?: string
}

function dataURL(blob: Blob, type: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result as string)
    reader.onerror = () => reject(reader.error ?? new Error('The file could not be read.'))
    reader.readAsDataURL(new Blob([blob], { type }))
  })
}

/** The file's text, or an image as a data URL. */
export async function readFile({ title, url, size }: PreviewFile): Promise<string> {
  const kind = previewKind(title)
  const limit = kind === 'image' || kind === 'html' || kind === 'notebook' ? MEDIA_LIMIT : TEXT_LIMIT
  if (size > limit) throw new Error(`Preview is limited to files up to ${fmtBytes(limit)} — download the file instead.`)
  if (kind === 'image') return dataURL(await api.getBlob(url), imageType(title)!)
  const text = await api.getText(url)
  if (text.includes('\0')) throw new Error('This file is not text — download it instead.')
  return text
}
