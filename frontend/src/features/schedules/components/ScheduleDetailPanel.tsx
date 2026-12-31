import { useMemo, useState } from 'react'
import { Link } from '@/lib/router'
import { History, Power, Trash2 } from 'lucide-react'
import { DataGrid, DataGridPaginationBar } from '@loykin/gridkit'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { Badge } from '@/components/ui/badge'
import { IconButton } from '@/components/ui/icon-button'
import { useSchedule, useSchedulePipeline, useToggleSchedule } from '@/features/schedules/hooks'
import { useRuns } from '@/features/runs/hooks'
import { useProjectId } from '@/features/projects/context'
import { makeScheduleRunColumns } from '@/features/schedules/columns'
import { fmtDate } from '@/lib/format'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import type { Schedule } from '../types'
import { PanelCloseButton, PanelPlaceholder } from '@/shared/components/PanelPlaceholder'
import { DeleteScheduleDialog } from './DeleteScheduleDialog'
import { BackfillScheduleDialog } from './BackfillScheduleDialog'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useCan } from '@/features/projects/access'

const RUNS_PAGE_SIZE = 5

const TYPE_LABEL: Record<string, string> = {
  immediate: 'Immediate',
  once: 'Once',
  cron: 'Cron',
}

export function ScheduleDetailPanel({ id }: { id: string }) {
  const { close } = useSidePanel()
  const projectId = useProjectId()
  const query = useSchedule(id)
  const schedule = query.data
  const [runsPageIndex, setRunsPageIndex] = useState(0)
  const runsQuery = useRuns({ schedule_id: id, limit: RUNS_PAGE_SIZE, offset: runsPageIndex * RUNS_PAGE_SIZE })
  const runsTotal = runsQuery.data?.total ?? 0
  const runColumns = useMemo(() => makeScheduleRunColumns(projectId, () => void close()), [projectId, close])
  const { yaml: pipelineYaml, templateVersion } = useSchedulePipeline(schedule)
  const toggle = useToggleSchedule()
  const deleteTarget = useDeleteTarget<Schedule>()
  const [backfillTarget, setBackfillTarget] = useState<Schedule | null>(null)
  const can = useCan()

  if (!schedule) return <PanelPlaceholder query={query} noun="schedule" />

  const isCron = schedule.schedule_type === 'cron'

  return (
    <>
    <PanelTemplate
      eyebrow={TYPE_LABEL[schedule.schedule_type] ?? schedule.schedule_type}
      title={schedule.name}
      actions={
        <div className="flex items-center gap-1">
          {isCron && (
            <IconButton icon={<Power />} label={schedule.enabled ? 'Disable' : 'Enable'}
              disabled={!can('PATCH /schedules/{id}')}
              onClick={() => toggle.mutate({ id: schedule.id, enabled: !schedule.enabled })}
              className={schedule.enabled ? 'text-primary hover:bg-primary/10' : ''} />
          )}
          <Badge variant="outline" className="text-[10px]">
            {TYPE_LABEL[schedule.schedule_type] ?? schedule.schedule_type}
          </Badge>
          {isCron && can('POST /schedules/{id}/backfill') && (
            <IconButton icon={<History />} label="Backfill"
              onClick={() => setBackfillTarget(schedule)} />
          )}
          {can('DELETE /schedules/{id}') && (
            <IconButton icon={<Trash2 />} label="Delete"
              onClick={() => deleteTarget.requestDelete(schedule)}
              className="text-destructive hover:bg-destructive/10" />
          )}
          <PanelCloseButton />
        </div>
      }
    >
      {toggle.isError && (
        <PanelTemplate.Section>
          <MutationErrors of={[toggle]} />
        </PanelTemplate.Section>
      )}
      <PanelTemplate.Section title="Details">
        <dl className="space-y-2">
          {isCron && (
            <PanelTemplate.Row label="Cron Expression (UTC)">{schedule.cron_expr || '—'}</PanelTemplate.Row>
          )}
          {schedule.schedule_type === 'once' && (
            <PanelTemplate.Row label="Scheduled At">{fmtDate(schedule.next_run_at)}</PanelTemplate.Row>
          )}
          <PanelTemplate.Row label="Status">
            {schedule.enabled ? (isCron ? 'Active' : 'Waiting') : (schedule.schedule_type === 'cron' ? 'Disabled' : 'Done')}
          </PanelTemplate.Row>
          <PanelTemplate.Row label="Last Run">
            {schedule.last_run_at ? fmtDate(schedule.last_run_at) : '—'}
          </PanelTemplate.Row>
          <PanelTemplate.Row label="Runs to Keep">
            {schedule.max_runs > 0 ? schedule.max_runs : 'All'}
          </PanelTemplate.Row>
          <PanelTemplate.Row label="Created">{fmtDate(schedule.created_at)}</PanelTemplate.Row>
          <PanelTemplate.Row label="Total Runs">{runsQuery.data ? runsTotal : '—'}</PanelTemplate.Row>
          {templateVersion && (
            <PanelTemplate.Row label="Pipeline Version">v{templateVersion.version}</PanelTemplate.Row>
          )}
        </dl>
      </PanelTemplate.Section>

      {(templateVersion?.description || (templateVersion?.tags && templateVersion.tags.length > 0)) && (
        <PanelTemplate.Section title="Pipeline">
          {templateVersion.description && (
            <p className="mb-2 text-xs text-muted-foreground">{templateVersion.description}</p>
          )}
          {templateVersion.tags && templateVersion.tags.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {templateVersion.tags.map(tag => (
                <Badge key={tag} variant="secondary" className="text-[10px]">{tag}</Badge>
              ))}
            </div>
          )}
        </PanelTemplate.Section>
      )}

      <PanelTemplate.Section title="Runs">
        {runsQuery.isError ? (
          <QueryErrorNotice message="Failed to load runs" error={runsQuery.error} onRetry={() => void runsQuery.refetch()} />
        ) : runsTotal === 0 ? (
          <p className="text-xs text-muted-foreground">
            {runsQuery.isLoading ? 'Loading…' : schedule.schedule_type === 'immediate' ? 'Running…' : 'No runs yet.'}
          </p>
        ) : (
          <>
            <DataGrid
              data={runsQuery.data?.items ?? []}
              columns={runColumns}
              enableSorting={false}
              tableWidthMode="fill-last"
              rowHeight={40}
              classNames={{ footer: 'pt-3' }}
              pagination={{
                pageSize: RUNS_PAGE_SIZE,
                pageIndex: runsPageIndex,
                pageCount: Math.max(1, Math.ceil(runsTotal / RUNS_PAGE_SIZE)),
                onPageChange: setRunsPageIndex,
              }}
              footer={(table) => <DataGridPaginationBar table={table} totalCount={runsTotal} pageSizes={[RUNS_PAGE_SIZE]} />}
            />
            <Link
              to={`/projects/${projectId}/runs`}
              className="mt-2 inline-block text-xs text-primary hover:underline"
              onClick={() => void close()}
            >
              View all runs →
            </Link>
          </>
        )}
      </PanelTemplate.Section>

      <PanelTemplate.Section title="Pipeline YAML">
        <pre className="overflow-x-auto rounded border border-border bg-muted/30 p-2 text-xs leading-6 text-muted-foreground">
          {pipelineYaml || '(empty)'}
        </pre>
      </PanelTemplate.Section>
    </PanelTemplate>

    <DeleteScheduleDialog target={deleteTarget} onDeleted={() => void close()} />
    <BackfillScheduleDialog schedule={backfillTarget} onClose={() => setBackfillTarget(null)} />
    </>
  )
}
