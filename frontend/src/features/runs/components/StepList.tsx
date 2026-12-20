// runs feature — Step list component
import { RefreshCw } from 'lucide-react'
import { DataGrid, DataGridPaginationCompact, type DataGridColumnDef } from '@loykin/gridkit'
import { PanelTemplate } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { Button } from '@/components/ui/button'
import StatusBadge from '@/shared/components/StatusBadge'
import { RowActions } from '@/shared/components/RowActions'
import type { Step } from '../types'
import { toneAction, toneText } from '@/shared/status'
import { fmtDuration, fmtTime } from '@/lib/format'
import { useCan } from '@/features/projects/access'

function formatStepTime(value?: string): string {
  if (!value) return '—'
  return fmtTime(value)
}

interface StepListProps {
  steps: Step[]
  selectedId: string | null
  onSelect: (id: string) => void
  onRetry?: (stepName: string) => void
}

export function StepList({ steps, selectedId, onSelect, onRetry }: StepListProps) {
  const canRetry = useCan()('POST /runs/{id}/steps/{step}/retry')
  const columns: DataGridColumnDef<Step>[] = [
    {
      accessorKey: 'step_name',
      header: 'Step',
      meta: { minWidth: 220, flex: 1 },
      cell: ({ row }) => (
        <Button
          type="button"
          variant="link"
          size="xs"
          onClick={() => onSelect(row.original.step_name)}
          className={selectedId === row.original.step_name ? 'px-0 text-primary' : 'px-0 text-foreground'}
        >
          {row.original.step_name}
        </Button>
      ),
    },
    {
      accessorKey: 'status',
      header: 'Status',
      meta: { minWidth: 140 },
      cell: ({ row }) => <StatusBadge status={row.original.status} />,
    },
    {
      accessorKey: 'started_at',
      header: 'Started',
      meta: { minWidth: 140 },
      cell: ({ row }) => <span className="text-muted-foreground">{formatStepTime(row.original.started_at)}</span>,
    },
    {
      id: 'duration',
      header: 'Duration',
      meta: { minWidth: 120, align: 'right' },
      cell: ({ row }) => <span className="text-muted-foreground">{fmtDuration(row.original.started_at, row.original.ended_at)}</span>,
    },
    {
      id: 'error',
      header: 'Error',
      meta: { minWidth: 240, flex: 1 },
      cell: ({ row }) => (
        <span className={`block truncate text-xs ${toneText.danger}`}>{row.original.error ?? '—'}</span>
      ),
    },
    ...(onRetry && canRetry ? [{
      id: 'actions',
      header: '',
      meta: { minWidth: 90, align: 'right' as const },
      cell: ({ row }: { row: { original: Step } }) => (
        <RowActions>
          <IconButton icon={<RefreshCw />} label="Retry"
            disabled={row.original.status !== 'failed'}
            onClick={(e) => {
              e.stopPropagation()
              onRetry(row.original.step_name)
            }}
            className={toneAction.warning} />
        </RowActions>
      ),
    }] : []),
  ]

  return (
    <PanelTemplate title="Steps" className="mb-4 h-auto" bodyClassName="p-0 [&_.dg-shell]:h-full [&_.dg-table-wrapper]:min-h-0 [&_.dg-table-wrapper]:flex-1">
      <DataGrid
        data={steps}
        columns={columns}
        tableWidthMode="fill-last"
        rowHeight={44}
        rowCursor
        onRowClick={(row) => onSelect(row.step_name)}
        pagination={{ pageSize: 10 }}
        footer={(table) => (
          <div className="flex h-9 items-center justify-between px-1 text-xs text-muted-foreground">
            <span>{steps.length} results</span>
            <DataGridPaginationCompact table={table} />
          </div>
        )}
      />
    </PanelTemplate>
  )
}
