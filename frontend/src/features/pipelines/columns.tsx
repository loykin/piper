import { useMemo } from 'react'
import { ExpandToggleCell, type DataGridColumnDef } from '@loykin/gridkit'
import { CalendarClock, CopyPlus, Play, Trash2 } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { Badge } from '@/components/ui/badge'
import { RowActions } from '@/shared/components/RowActions'
import { useCan } from '@/features/projects/access'
import type { PipelineTemplate } from './types'

function relativeTime(iso: string): string {
  const diff = Date.now() - new Date(iso).getTime()
  const min = Math.floor(diff / 60000)
  if (min < 1) return 'just now'
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr}h ago`
  return `${Math.floor(hr / 24)}d ago`
}

interface PipelineColumnCallbacks {
  onRun: (t: PipelineTemplate) => void
  onDeploy: (t: PipelineTemplate) => void
  onNewVersion: (t: PipelineTemplate) => void
  onDelete: (t: PipelineTemplate) => void
}

/**
 * The columns of the list, whose row is the newest version of a template, and
 * of the versions below a row.
 */
export function usePipelineColumns(callbacks: PipelineColumnCallbacks): Record<'templates' | 'versions', DataGridColumnDef<PipelineTemplate>[]> {
  const can = useCan()
  const canRun = can('POST /pipeline-templates/{id}/run')
  const canDeploy = can('POST /pipeline-templates/{id}/deploy')
  const canSubmit = can('POST /pipeline-templates')
  const canDelete = can('DELETE /pipeline-templates/{id}')
  const hasActions = canRun || canDeploy || canSubmit || canDelete
  return useMemo(() => {
  const versions: DataGridColumnDef<PipelineTemplate>[] = [
    {
      id: 'version',
      header: 'Version',
      size: 120,
      cell: ({ row }) => (
        <span className="inline-flex items-center gap-2 font-medium text-foreground">
          v{row.original.version}
          {row.original.client_id && <Badge variant="outline" className="text-xs" title={`Saved by the agent ${row.original.client_id}`}>Agent</Badge>}
        </span>
      ),
    },
    {
      id: 'description',
      header: 'Description',
      meta: { flex: 2, minWidth: 120 },
      cell: ({ row }) => (
        <span className="truncate text-xs text-muted-foreground">
          {row.original.description || '—'}
        </span>
      ),
    },
    {
      id: 'tags',
      header: 'Tags',
      meta: { flex: 1, minWidth: 80 },
      cell: ({ row }) => {
        const tags = row.original.tags ?? []
        if (tags.length === 0) return <span className="text-xs text-muted-foreground">—</span>
        return (
          <div className="flex flex-wrap gap-1">
            {tags.map(tag => (
              <Badge key={tag} variant="secondary" className="text-xs">{tag}</Badge>
            ))}
          </div>
        )
      },
    },
    {
      id: 'created_at',
      header: 'Submitted',
      size: 100,
      cell: ({ row }) => (
        <span className="text-xs text-muted-foreground" title={row.original.created_at}>
          {relativeTime(row.original.created_at)}
        </span>
      ),
    },
    ...(hasActions ? [{
      id: 'actions',
      header: '',
      size: 142,
      cell: ({ row }) => (
        <RowActions>
          {canRun && <IconButton icon={<Play />} label="Run" onClick={() => callbacks.onRun(row.original)} />}
          {canDeploy && (
            <IconButton
              icon={<CalendarClock />}
              label="Deploy to Schedule"
              onClick={() => callbacks.onDeploy(row.original)}
            />
          )}
          {canSubmit && (
            <IconButton
              icon={<CopyPlus />}
              label={`New version from v${row.original.version}`}
              onClick={() => callbacks.onNewVersion(row.original)}
            />
          )}
          {canDelete && (
            <IconButton
              icon={<Trash2 />}
              label="Delete"
              onClick={() => callbacks.onDelete(row.original)}
              className="text-destructive hover:bg-destructive/10"
            />
          )}
        </RowActions>
      ),
    } satisfies DataGridColumnDef<PipelineTemplate>] : []),
  ]
  return {
    versions,
    templates: [
      {
        id: 'expand',
        header: '',
        size: 40,
        cell: ({ row }) => (row.original.versions ?? 1) > 1 && <span onClick={event => event.stopPropagation()}><ExpandToggleCell row={row} /></span>,
      },
      {
        accessorKey: 'name',
        header: 'Name',
        meta: { flex: 2, minWidth: 180 },
        cell: ({ row: { original: { name, versions = 1 } } }) => (
          <span className="flex min-w-0 items-baseline gap-2">
            <span className="truncate font-medium text-foreground" title={name}>{name}</span>
            <span className="shrink-0 text-xs text-muted-foreground">{versions} version{versions === 1 ? '' : 's'}</span>
          </span>
        ),
      },
      ...versions,
    ],
  }
  }, [callbacks, canRun, canDeploy, canSubmit, canDelete, hasActions])
}
