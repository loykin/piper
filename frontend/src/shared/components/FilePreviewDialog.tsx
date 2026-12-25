import { useQuery } from '@tanstack/react-query'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { ApiError, parseError } from '@/lib/api'
import { errorMessage } from '@/lib/format'

const PREVIEW_LIMIT = 128 * 1024

/** A stored file to show: its download URL, its size, and what to call it. */
export interface PreviewFile {
  title: string
  url: string
  size: number
}

async function readText({ url, size }: PreviewFile): Promise<string> {
  if (size > PREVIEW_LIMIT) throw new Error('Preview is limited to files up to 128 KB — download the file instead.')
  const res = await fetch(url)
  if (!res.ok) throw new ApiError(res.status, await parseError(res), url)
  const text = await res.text()
  if (text.includes('\0')) throw new Error('This file is not text — download it instead.')
  return text
}

/** Shows a small text file of the project's store. */
export function FilePreviewDialog({ file, onClose }: { file: PreviewFile | null; onClose: () => void }) {
  const query = useQuery({
    queryKey: ['file-preview', file?.url],
    queryFn: () => readText(file!),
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
        ) : (
          <pre className="max-h-[68vh] overflow-auto text-xs leading-5 text-foreground">{query.data ?? 'Loading…'}</pre>
        )}
      </DialogContent>
    </Dialog>
  )
}
