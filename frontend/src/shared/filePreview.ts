export type PreviewKind = 'image' | 'html' | 'table' | 'notebook' | 'text'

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
