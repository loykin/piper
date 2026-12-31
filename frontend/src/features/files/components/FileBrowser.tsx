import { useMemo, useRef, useState } from 'react'
import { Download, Eye, File, Folder, RefreshCw, Search, Trash2, Upload } from 'lucide-react'
import { DataBodyTemplate } from '@loykin/designkit'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { FilterInput } from '@loykin/filter-input'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { fileURL } from '@/features/files/api'
import { useDeleteFiles, useFilesPaged, useUploadFiles } from '@/features/files/hooks'
import type { FileEntry } from '@/features/files/types'
import { useCan } from '@/features/projects/access'
import { errorMessage, fmtBytes, fmtDate } from '@/lib/format'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { FilePreviewDialog } from '@/shared/components/FilePreviewDialog'
import type { PreviewFile } from '@/shared/filePreview'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { RowActions } from '@/shared/components/RowActions'
import { useDebouncedValue } from '@/shared/hooks/useDebouncedValue'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { resourceState } from '@/shared/queryState'

const PAGE_SIZE = 20

function baseName(entry: FileEntry): string {
  return entry.path.replace(/\/$/, '').split('/').at(-1) ?? ''
}

/** What a row is called in a sentence. */
function describe(entry: FileEntry): string {
  return entry.path.replace(/\/$/, '')
}

/**
 * One folder of the project's store. Keyed by folder on the page, so paging,
 * search and selection start over in each one.
 */
export function FileBrowser({ projectId, folder, onOpenFolder }: {
  projectId: string
  /** The folder shown, relative to the project; '' is the project's own. */
  folder: string
  onOpenFolder: (path: string) => void
}) {
  const can = useCan()
  const canDelete = can('DELETE /files/{path}')
  const canUpload = can('PUT /files/{path}')
  const uploadFiles = useUploadFiles()
  const fileInput = useRef<HTMLInputElement>(null)
  const [pageIndex, setPageIndex] = useState(0)
  const [search, setSearch] = useState('')
  const begins = useDebouncedValue(search.trim())
  const prefix = folder && `${folder}/`
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [preview, setPreview] = useState<PreviewFile | null>(null)
  const query = useFilesPaged(prefix + begins, PAGE_SIZE, pageIndex * PAGE_SIZE)
  const total = query.data?.total ?? 0
  const entries = query.data?.items ?? []
  // Only what is on screen can be deleted together.
  const selectedEntries = entries.filter(e => selected.has(e.path))
  const deleteFiles = useDeleteFiles()
  const deleteTarget = useDeleteTarget<FileEntry[]>()
  const { requestDelete } = deleteTarget

  const columns = useMemo<DataGridColumnDef<FileEntry>[]>(() => [
    {
      accessorKey: 'path',
      header: 'Name',
      size: 520,
      cell: ({ row: { original: entry } }) => {
        const Icon = entry.is_dir ? Folder : File
        return (
          <span className="flex min-w-0 items-center gap-2">
            <Icon className="size-4 shrink-0 text-muted-foreground" />
            <span className="truncate font-medium" title={entry.path}>{baseName(entry)}</span>
          </span>
        )
      },
    },
    {
      accessorKey: 'size',
      header: 'Size',
      size: 100,
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.is_dir ? '—' : fmtBytes(row.original.size)}</span>,
    },
    {
      accessorKey: 'modified_at',
      header: 'Modified',
      size: 190,
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{row.original.is_dir ? '—' : fmtDate(row.original.modified_at)}</span>,
    },
    {
      id: 'actions',
      header: '',
      size: 116,
      meta: { align: 'right' },
      cell: ({ row: { original: entry } }) => (
        <RowActions>
          {!entry.is_dir && (
            <>
              <IconButton icon={<Eye />} label="Preview"
                onClick={e => { e.stopPropagation(); setPreview({ title: entry.path, url: fileURL(projectId, entry.path), size: entry.size }) }} />
              <IconButton icon={<Download />} label="Download"
                onClick={e => { e.stopPropagation(); window.open(fileURL(projectId, entry.path), '_blank', 'noopener,noreferrer') }} />
            </>
          )}
          {canDelete && (
            <IconButton icon={<Trash2 />} label="Delete"
              onClick={e => { e.stopPropagation(); requestDelete([entry]) }}
              className="text-destructive hover:bg-destructive/10" />
          )}
        </RowActions>
      ),
    },
  ], [projectId, canDelete, requestDelete])

  const targets = deleteTarget.target ?? []
  const only = targets.length === 1 ? targets[0] : undefined
  const failed = query.isError && resourceState(query) === 'failed'

  return (
    <>
      <DataBodyTemplate.Resource
        toolbarLeft={
          <div className="w-52">
            <FilterInput
              config={{ key: 'fileSearch', type: 'text', placeholder: 'Name begins with…', display: { size: 'sm', leadingIcon: <Search /> } }}
              value={search}
              onChange={v => { setSearch(typeof v === 'string' ? v : ''); setPageIndex(0) }}
            />
          </div>
        }
        toolbarRight={
          <>
            {canDelete && selectedEntries.length > 0 && (
              <Button variant="destructive" size="sm" onClick={() => requestDelete(selectedEntries)}>
                <Trash2 className="mr-1.5 size-3.5" />
                Delete Selected ({selectedEntries.length})
              </Button>
            )}
            {canUpload && (
              <>
                <input
                  ref={fileInput}
                  type="file"
                  multiple
                  hidden
                  aria-label="Files to Upload"
                  onChange={e => {
                    const files = Array.from(e.target.files ?? [])
                    e.target.value = ''
                    if (files.length > 0) uploadFiles.mutate({ folder: prefix, files })
                  }}
                />
                <Button variant="outline" size="sm" onClick={() => fileInput.current?.click()} disabled={uploadFiles.isPending}>
                  <Upload className="mr-1.5 size-3.5" />
                  {uploadFiles.isPending ? 'Uploading…' : 'Upload'}
                </Button>
              </>
            )}
            <Button variant="outline" size="sm" aria-label="Refresh" onClick={() => void query.refetch()} disabled={query.isFetching}>
              <RefreshCw className={query.isFetching ? 'size-4 animate-spin' : 'size-4'} />
            </Button>
          </>
        }
        notice={failed
          ? <QueryErrorNotice message="Failed to load files" error={query.error} onRetry={() => void query.refetch()} />
          : uploadFiles.isError && <p role="alert" className="text-sm text-destructive">Upload failed: {errorMessage(uploadFiles.error)}</p>}
      >
        <DataGrid
          data={query.isError ? [] : entries}
          columns={columns}
          isLoading={query.isPending}
          emptyMessage={failed ? undefined : 'No files here.'}
          tableWidthMode="fill-last"
          rowHeight={44}
          rowCursor
          onRowClick={entry => {
            if (entry.is_dir) onOpenFolder(entry.path)
            else setPreview({ title: entry.path, url: fileURL(projectId, entry.path), size: entry.size })
          }}
          checkboxConfig={canDelete ? {
            getRowId: entry => entry.path,
            selectedIds: selected,
            onSelectAll: (rows, checked) => setSelected(new Set(checked ? rows.map(row => row.original.path) : [])),
            onSelectOne: (path, checked) => setSelected(prev => {
              const next = new Set(prev)
              if (checked) next.add(path)
              else next.delete(path)
              return next
            }),
          } : undefined}
          classNames={{ footer: 'pt-3' }}
          pagination={{
            pageSize: PAGE_SIZE,
            pageIndex,
            pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)),
            onPageChange: index => { setPageIndex(index); setSelected(new Set()) },
          }}
          footer={(table) => <DataGridPaginationBar table={table} totalCount={total} />}
        />
      </DataBodyTemplate.Resource>

      <FilePreviewDialog file={preview} onClose={() => setPreview(null)} />

      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun={only ? (only.is_dir ? 'folder' : 'file') : 'selection'}
        description={
          <>
            {only ? `${describe(only)} will be deleted` : `${targets.map(describe).join(', ')} will be deleted`}
            {targets.some(t => t.is_dir) ? ' with everything in it.' : '.'} This cannot be undone. A service, run or template that reads these files no longer finds them.
          </>
        }
        error={deleteTarget.error}
        pending={deleteFiles.isPending}
        onConfirm={() => void deleteTarget.confirm(async entries => {
          await deleteFiles.mutateAsync(entries.map(e => e.path))
          setSelected(new Set())
        })}
      />
    </>
  )
}
