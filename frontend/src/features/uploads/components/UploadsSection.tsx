import { useState } from 'react'
import { Plus, RefreshCw, Trash2 } from 'lucide-react'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { useSidePanel } from '@loykin/side-panel'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { useUploads, useDeleteUpload } from '@/features/uploads/hooks'
import type { Upload } from '@/features/uploads/types'
import { RowActions } from '@/shared/components/RowActions'
import { fmtBytes, fmtDate } from '@/lib/format'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { useCan } from '@/features/projects/access'
import { useNavigate } from '@/lib/router'
import { NewUploadDialog } from './NewUploadDialog'
import { UploadDetailPanel } from './UploadDetailPanel'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

// ── Uploads ─────────────────────────────────────────────────────────────────
// This project's uploads: named, write-once folders a ModelService can serve
// with from_upload. Create and delete are the only mutations; a row opens a
// read-only file list.

export function UploadsSection({ projectId }: { projectId: string }) {
  const { open, close } = useSidePanel()
  const can = useCan()
  const navigate = useNavigate()
  const list = useListState()
  const uploadsQuery = useUploads(list.query)
  const deleteUpload = useDeleteUpload()
  const deleteTarget = useDeleteTarget<string>()
  const [createOpen, setCreateOpen] = useState(false)

  const columns: DataGridColumnDef<Upload>[] = [
    {
      accessorKey: 'name',
      header: 'Name',
      meta: { minWidth: 220, flex: 1 },
      cell: ({ row }) => <span className="block truncate font-medium">{row.original.name}</span>,
    },
    {
      accessorKey: 'file_count',
      header: 'Files',
      meta: { minWidth: 80 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.file_count}</span>,
    },
    {
      accessorKey: 'size_bytes',
      header: 'Size',
      meta: { minWidth: 90 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtBytes(row.original.size_bytes)}</span>,
    },
    {
      accessorKey: 'modified_at',
      header: 'Modified',
      meta: { minWidth: 160 },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDate(row.original.modified_at)}</span>,
    },
    {
      id: 'actions',
      header: '',
      meta: { minWidth: 120, align: 'right' },
      cell: ({ row }) => (
        <RowActions>
          {can('POST /services') && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              aria-label={`Deploy ${row.original.name}`}
              onClick={() => void navigate(`/projects/${projectId}/serving/new?${new URLSearchParams({ upload: row.original.name }).toString()}`)}
              className="h-6 px-2 text-xs"
            >
              Deploy
            </Button>
          )}
          {can('DELETE /uploads/{name}') && (
            <IconButton
              icon={<Trash2 />}
              label="Delete"
              disabled={deleteUpload.isPending && deleteUpload.variables === row.original.name}
              onClick={e => { e.stopPropagation(); deleteTarget.requestDelete(row.original.name) }}
              className="text-destructive hover:bg-destructive/10"
            />
          )}
        </RowActions>
      ),
    },
  ]

  return (
    <>
      <ResourceList
        list={list}
        query={uploadsQuery}
        columns={columns}
        sorts={['name', 'file_count', 'size_bytes', 'modified_at']}
        noun="models"
        toolbarRight={
          <>
            <Button
              variant="outline"
              size="sm"
              aria-label="Refresh"
              onClick={() => void uploadsQuery.refetch()}
              disabled={uploadsQuery.isFetching}
            >
              <RefreshCw className={uploadsQuery.isFetching ? 'size-4 animate-spin' : 'size-4'} />
            </Button>
            {can('POST /uploads') && (
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                <Plus className="mr-1.5 size-3.5" />
                Upload Model
              </Button>
            )}
          </>
        }
        onRowClick={upload => open(
          <UploadDetailPanel projectId={projectId} upload={upload} onDelete={u => deleteTarget.requestDelete(u.name)} />,
          { size: 480 },
        )}
      />

      <NewUploadDialog open={createOpen} onOpenChange={setCreateOpen} />

      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun="model"
        description={`"${deleteTarget.target}" and its files will be permanently deleted. A model a service uses cannot be deleted.`}
        error={deleteTarget.error}
        pending={deleteUpload.isPending}
        onConfirm={() => void deleteTarget.confirm(async name => {
          await deleteUpload.mutateAsync(name)
          void close()
        })}
      />
    </>
  )
}
