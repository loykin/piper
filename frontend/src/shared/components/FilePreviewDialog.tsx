import { lazy, Suspense } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { errorMessage } from '@/lib/format'
import { CatchBoundary } from '@/lib/router'
import { parseTable, previewKind, readFile, type PreviewFile } from '@/shared/filePreview'

// Only a notebook and a Markdown file need the markdown renderer.
const NotebookPreview = lazy(() => import('./NotebookPreview'))
const MarkdownText = lazy(() => import('./NotebookPreview').then(module => ({ default: module.MarkdownText })))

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
    case 'markdown':
      return (
        <div className="max-h-[68vh] overflow-auto">
          <Suspense fallback={<p className="text-xs text-muted-foreground">Loading…</p>}><MarkdownText text={content} /></Suspense>
        </div>
      )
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
