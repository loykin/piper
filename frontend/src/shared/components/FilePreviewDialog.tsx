import { lazy, Suspense } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import { errorMessage, fmtBytes } from '@/lib/format'
import { CatchBoundary } from '@/lib/router'
import { imageType, parseTable, previewKind } from '@/shared/filePreview'

// Only a notebook needs the markdown renderer.
const NotebookPreview = lazy(() => import('./NotebookPreview'))

const TEXT_LIMIT = 128 * 1024
/** Reports and notebooks carry their pictures in the file itself. */
const MEDIA_LIMIT = 10 * 1024 * 1024

/** A stored file to show: its download URL, its size, and its path as the title. */
export interface PreviewFile {
  title: string
  url: string
  size: number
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
async function readFile({ title, url, size }: PreviewFile): Promise<string> {
  const kind = previewKind(title)
  const limit = kind === 'image' || kind === 'html' || kind === 'notebook' ? MEDIA_LIMIT : TEXT_LIMIT
  if (size > limit) throw new Error(`Preview is limited to files up to ${fmtBytes(limit)} — download the file instead.`)
  if (kind === 'image') return dataURL(await api.getBlob(url), imageType(title)!)
  const text = await api.getText(url)
  if (text.includes('\0')) throw new Error('This file is not text — download it instead.')
  return text
}

function FileContent({ title, content }: { title: string; content: string }) {
  switch (previewKind(title)) {
    case 'image':
      return <img src={content} alt={title} className="mx-auto max-h-[68vh] max-w-full object-contain" />
    case 'html':
      // A step wrote this page. Without allow-same-origin its scripts run apart
      // from Piper: they reach neither the page around them nor the session.
      // It has no theme of Piper's: a page that sets no background expects white.
      return <iframe title={title} srcDoc={content} sandbox="allow-scripts" className="h-[68vh] w-full rounded border border-border" style={{ background: 'white' }} />
    case 'table': {
      const [header = [], ...rows] = parseTable(content, title.toLowerCase().endsWith('.tsv') ? '\t' : ',')
      return (
        <div className="max-h-[68vh] overflow-auto">
          <table className="w-full text-left text-xs">
            <thead className="sticky top-0 bg-background">
              <tr>{header.map((cell, i) => <th key={i} className="border-b border-border px-2 py-1 font-medium">{cell}</th>)}</tr>
            </thead>
            <tbody>
              {rows.map((row, i) => (
                <tr key={i} className="border-b border-border/50">
                  {row.map((cell, j) => <td key={j} className="px-2 py-1 font-mono">{cell}</td>)}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )
    }
    case 'notebook':
      return (
        // What a notebook holds may break its rendering, which must not take the page with it.
        <CatchBoundary getResetKey={() => content} errorComponent={() => <p className="text-sm text-destructive">This notebook could not be shown — download it instead.</p>}>
          <Suspense fallback={<p className="text-xs text-muted-foreground">Loading…</p>}>
            <NotebookPreview content={content} />
          </Suspense>
        </CatchBoundary>
      )
    default:
      return <pre className="max-h-[68vh] overflow-auto text-xs leading-5 text-foreground">{content}</pre>
  }
}

/** Shows a file of the project's store: an image, an HTML page, a table, a notebook or text. */
export function FilePreviewDialog({ file, onClose }: { file: PreviewFile | null; onClose: () => void }) {
  const query = useQuery({
    queryKey: ['file-preview', file?.url],
    queryFn: () => readFile(file!),
    enabled: file !== null,
    retry: false,
    gcTime: 0,
  })
  return (
    <Dialog open={file !== null} onOpenChange={open => { if (!open) onClose() }}>
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle className="font-mono text-xs text-muted-foreground">{file?.title}</DialogTitle>
        </DialogHeader>
        {query.isError ? (
          <p className="text-sm text-destructive">{errorMessage(query.error)}</p>
        ) : file && query.data !== undefined ? (
          <FileContent title={file.title} content={query.data} />
        ) : (
          <p className="text-xs text-muted-foreground">Loading…</p>
        )}
      </DialogContent>
    </Dialog>
  )
}
