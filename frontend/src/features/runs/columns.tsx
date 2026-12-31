import type { DataGridColumnDef } from '@loykin/gridkit'
import StatusBadge from '@/shared/components/StatusBadge'
import type { Run } from './api'
import { RunPipelineName } from './components/RunPipelineName'
import { useRunSteps } from './hooks'
import { isRunLive } from './status'
import type { ExperimentSummary } from './types'
import { statusTone, toneFill, toneText } from '@/shared/status'
import { fmtDate, fmtDuration } from '@/lib/format'

// ── Helpers ───────────────────────────────────────────────────────────────────

/**
 * The run's steps, read from their own resource (GET /runs/{id}/steps);
 * polled only while the run is live.
 */
function StepDots({ run }: { run: Run }) {
  const { data: steps = [] } = useRunSteps(run.id, isRunLive(run.status))
  if (!steps.length) return <span className="text-xs text-muted-foreground">—</span>
  return (
    <div className="flex flex-wrap items-center gap-1">
      {steps.map((s) => (
        <span
          key={s.step_name}
          title={`${s.step_name}: ${s.status}`}
          className={`inline-block h-3.5 w-3.5 rounded-sm ${toneFill[statusTone(s.status)]}${s.status === 'running' ? ' animate-pulse' : ''}`}
        />
      ))}
    </div>
  )
}

// ── Run columns (no state dependency) ────────────────────────────────────────

export const runColumns: DataGridColumnDef<Run>[] = [
  {
    id: 'schedule',
    header: 'Schedule',
    meta: { minWidth: 140 },
    cell: ({ row: { original: run } }) => run.schedule_id
      ? <span className="block truncate text-xs">{run.schedule_name || run.schedule_id.slice(0, 8)}</span>
      : <span className="text-xs text-muted-foreground">—</span>,
  },
  {
    accessorKey: 'started_at',
    header: 'Started',
    meta: { minWidth: 160 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">
        {fmtDate(row.original.started_at)}
      </span>
    ),
  },
  {
    accessorKey: 'pipeline_name',
    header: 'Pipeline',
    meta: { minWidth: 140, flex: 1 },
    cell: ({ row }) => (
      <div className="text-sm"><RunPipelineName run={row.original} /></div>
    ),
  },
  {
    accessorKey: 'name',
    header: 'Name',
    meta: { minWidth: 120 },
    cell: ({ row }) => row.original.name
      ? <span className="block truncate text-xs" title={row.original.name}>{row.original.name}</span>
      : <span className="text-xs text-muted-foreground">—</span>,
  },
  {
    accessorKey: 'status',
    header: 'Status',
    meta: { minWidth: 120 },
    cell: ({ row }) => <StatusBadge status={row.original.status} />,
  },
  {
    id: 'steps',
    header: 'Steps',
    meta: { minWidth: 160 },
    cell: ({ row }) => <StepDots run={row.original} />,
  },
  {
    id: 'duration',
    header: 'Duration',
    meta: { minWidth: 100 },
    cell: ({ row }) => (
      <span className="text-xs text-muted-foreground">
        {fmtDuration(row.original.started_at, row.original.ended_at)}
      </span>
    ),
  },
  {
    accessorKey: 'id',
    header: 'Run ID',
    meta: { minWidth: 200 },
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs text-primary" title={row.original.id}>
        {row.original.id}
      </span>
    ),
  },
]

// ── Experiment columns ────────────────────────────────────────────────────────

export const experimentColumns: DataGridColumnDef<ExperimentSummary>[] = [
  { id: 'name',    header: 'Experiment',  accessorKey: 'name',    meta: { minWidth: 220 } },
  { id: 'runs',    header: 'Runs',        accessorKey: 'runs',    meta: { minWidth: 80 } },
  { id: 'success', header: 'Success',     accessorKey: 'success', meta: { minWidth: 80 },
    cell: ({ row }) => <span className={toneText.success}>{row.original.success}</span> },
  { id: 'failed',  header: 'Failed',      accessorKey: 'failed',  meta: { minWidth: 80 },
    cell: ({ row }) => row.original.failed > 0
      ? <span className={toneText.danger}>{row.original.failed}</span>
      : <span>{row.original.failed}</span> },
  { id: 'running', header: 'Running',     accessorKey: 'running', meta: { minWidth: 80 },
    cell: ({ row }) => row.original.running > 0
      ? <span className={toneText.info}>{row.original.running}</span>
      : <span>{row.original.running}</span> },
  { id: 'latest',  header: 'Latest Run',  accessorKey: 'latest',
    cell: ({ row }) => (
      <span className="text-muted-foreground text-xs">
        {fmtDate(row.original.latest)}
      </span>
    ) },
]
