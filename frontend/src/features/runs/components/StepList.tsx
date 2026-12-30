// runs feature — Step list component
import { DataGrid, DataGridPaginationCompact, type DataGridColumnDef } from '@loykin/gridkit'
import { PanelTemplate } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import StatusBadge from '@/shared/components/StatusBadge'
import type { Step } from '../types'
import { toneText } from '@/shared/status'
import { fmtDuration, fmtTime } from '@/lib/format'

function formatStepTime(value?: string): string {
  if (!value) return '—'
  return fmtTime(value)
}

interface StepListProps {
  steps: Step[]
  selectedId: string | null
  onSelect: (id: string) => void
}

export function StepList({ steps, selectedId, onSelect }: StepListProps) {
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
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{formatStepTime(row.original.started_at)}</span>,
    },
    {
      id: 'duration',
      header: 'Duration',
      meta: { minWidth: 120, align: 'right' },
      cell: ({ row }) => <span className="text-xs text-muted-foreground">{fmtDuration(row.original.started_at, row.original.ended_at)}</span>,
    },
    {
      id: 'error',
      header: 'Error',
      meta: { minWidth: 240, flex: 1 },
      cell: ({ row }) => (
        <span className={`block truncate text-xs ${toneText.danger}`}>{row.original.error ?? '—'}</span>
      ),
    },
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
