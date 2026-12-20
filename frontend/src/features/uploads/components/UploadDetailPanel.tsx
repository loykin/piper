import { Download, Trash2 } from 'lucide-react'
import { PanelTemplate } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { uploadFileURL, type Upload } from '@/features/uploads/api'
import { useUpload } from '@/features/uploads/hooks'
import { fmtBytes, fmtDate } from '@/lib/format'
import { PanelCloseButton } from '@/shared/components/PanelPlaceholder'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useCan } from '@/features/projects/access'

interface UploadDetailPanelProps {
  projectId: string
  upload: Upload
  onDelete: (upload: Upload) => void
}

// Read-only: an upload never changes after it is created. Each file can be
// downloaded; the only mutation is deleting the whole upload.
export function UploadDetailPanel({ projectId, upload, onDelete }: UploadDetailPanelProps) {
  const can = useCan()
  const detail = useUpload(upload.name)
  const files = detail.data?.files ?? []

  function download(path: string) {
    window.open(uploadFileURL(projectId, upload.name, path), '_blank', 'noopener,noreferrer')
  }

  return (
    <PanelTemplate
      eyebrow="Upload"
      title={upload.name}
      actions={
        <div className="flex items-center gap-1">
          {can('DELETE /uploads/{name}') && (
            <IconButton
              icon={<Trash2 />}
              label="Delete"
              className="text-destructive hover:bg-destructive/10"
              onClick={() => onDelete(upload)}
            />
          )}
          <PanelCloseButton />
        </div>
      }
    >
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          <PanelTemplate.Row label="Name"><span className="font-mono text-xs">{upload.name}</span></PanelTemplate.Row>
          <PanelTemplate.Row label="Files">{upload.file_count}</PanelTemplate.Row>
          <PanelTemplate.Row label="Size">{fmtBytes(upload.size_bytes)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Created">{fmtDate(upload.created_at)}</PanelTemplate.Row>
          {upload.created_by && <PanelTemplate.Row label="Created by">{upload.created_by}</PanelTemplate.Row>}
        </dl>
      </PanelTemplate.Section>
      <PanelTemplate.Section title="Files">
        {detail.isError ? (
          <QueryErrorNotice message="Failed to load files" error={detail.error} onRetry={() => void detail.refetch()} />
        ) : detail.isPending ? (
          <p className="text-sm text-muted-foreground">Loading…</p>
        ) : (
          <ul className="space-y-1">
            {files.map(f => (
              <li key={f.path} className="flex items-center justify-between gap-2">
                <span className="min-w-0 truncate font-mono text-xs" title={f.path}>{f.path}</span>
                <span className="flex shrink-0 items-center gap-1">
                  <span className="text-xs text-muted-foreground">{fmtBytes(f.size)}</span>
                  <IconButton icon={<Download />} label={`Download ${f.path}`} onClick={() => download(f.path)} />
                </span>
              </li>
            ))}
          </ul>
        )}
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
