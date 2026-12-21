import { useNavigate, useParams } from '@/lib/router'
import { useMemo, useState } from 'react'
import { useProjectId } from '@/features/projects/context'
import { History, Power, Trash2 } from 'lucide-react'
import { DataGrid, DataGridPaginationBar } from '@loykin/gridkit'
import { DetailBodyTemplate, PageTopBar } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { Badge } from '@/components/ui/badge'
import RunDAG from '@/features/runs/components/RunDAG'
import { useSchedule, useSchedulePipeline, useToggleSchedule } from '@/features/schedules/hooks'
import { useRunsPaged } from '@/features/runs/hooks'
import { makeScheduleRunColumns } from '@/features/schedules/columns'
import type { Schedule } from '@/features/schedules/types'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { fmtDate } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { DeleteScheduleDialog } from '@/features/schedules/components/DeleteScheduleDialog'
import { BackfillScheduleDialog } from '@/features/schedules/components/BackfillScheduleDialog'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { PageState } from '@/shared/components/PageState'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useCan } from '@/features/projects/access'

const RUNS_PAGE_SIZE = 10

const TYPE_LABEL: Record<string, string> = {
  immediate: 'Immediate',
  once: 'Once',
  cron: 'Cron',
}

export default function ScheduleDetailPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const projectId = useProjectId()
  const scheduleQuery = useSchedule(id!)
  const schedule = scheduleQuery.data
  const [runsPageIndex, setRunsPageIndex] = useState(0)
  const runsQuery = useRunsPaged({ schedule_id: id!, limit: RUNS_PAGE_SIZE, offset: runsPageIndex * RUNS_PAGE_SIZE })
  const runsTotal = runsQuery.data?.total ?? 0
  const toggle = useToggleSchedule()
  const runColumns = useMemo(() => makeScheduleRunColumns(projectId), [projectId])
  const deleteTarget = useDeleteTarget<Schedule>()
  const [backfillTarget, setBackfillTarget] = useState<Schedule | null>(null)
  const can = useCan()
  const { yaml: pipelineYaml, templateVersion } = useSchedulePipeline(schedule)

  if (!schedule) {
    return (
      <PageState
        query={scheduleQuery}
        noun="schedule"
        topBar={<PageTopBar left={<PageCrumbs items={['Pipelines', { label: 'Schedules', to: `/projects/${projectId}/schedules` }, id ?? '']} />} />}
      />
    )
  }

  const isCron = schedule.schedule_type === 'cron'

  return (
    <>
    <DetailBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={['Pipelines', { label: 'Schedules', to: `/projects/${projectId}/schedules` }, schedule?.name ?? id ?? '']} />} />}
      title={schedule?.name ?? '…'}
      description={schedule ? `${TYPE_LABEL[schedule.schedule_type] ?? schedule.schedule_type} schedule` : ''}
      actions={schedule && (
        <div className="flex items-center gap-0.5">
          {isCron && (
            <IconButton icon={<Power />} label={schedule.enabled ? 'Disable' : 'Enable'}
              disabled={!can('PATCH /schedules/{id}')}
              onClick={() => toggle.mutate({ id: schedule.id, enabled: !schedule.enabled })}
              className={schedule.enabled ? 'text-primary hover:bg-primary/10' : ''} />
          )}
          <Badge variant="outline">{TYPE_LABEL[schedule.schedule_type] ?? schedule.schedule_type}</Badge>
          {isCron && can('POST /schedules/{id}/backfill') && (
            <IconButton icon={<History />} label="Backfill"
              onClick={() => setBackfillTarget(schedule)} />
          )}
          {can('DELETE /schedules/{id}') && (
            <IconButton icon={<Trash2 />} label="Delete"
              onClick={() => deleteTarget.requestDelete(schedule)}
              className="text-destructive hover:bg-destructive/10" />
          )}
        </div>
      )}
    >
      {toggle.isError && (
        <DetailBodyTemplate.Section>
          <MutationErrors of={[toggle]} />
        </DetailBodyTemplate.Section>
      )}
      <DetailBodyTemplate.Section title="Details" surface="bordered">
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            {isCron && (
              <div>
                <dt className="text-xs text-muted-foreground">Cron Expression (UTC)</dt>
                <dd className="mt-1 font-mono text-sm">{schedule.cron_expr || '-'}</dd>
              </div>
            )}
            {schedule.schedule_type === 'once' && (
              <div>
                <dt className="text-xs text-muted-foreground">Scheduled At</dt>
                <dd className="mt-1 text-sm">{fmtDate(schedule.next_run_at)}</dd>
              </div>
            )}
            <div>
              <dt className="text-xs text-muted-foreground">Status</dt>
              <dd className="mt-1 text-sm">
                {schedule.enabled ? (isCron ? 'Active' : 'Waiting') : (schedule.schedule_type === 'cron' ? 'Disabled' : 'Done')}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Last Run</dt>
              <dd className="mt-1 text-sm">
                {schedule.last_run_at ? fmtDate(schedule.last_run_at) : '-'}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Retention</dt>
              <dd className="mt-1 text-sm">
                {schedule.max_runs > 0 ? `Keep last ${schedule.max_runs}` : 'Unlimited'}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Created</dt>
              <dd className="mt-1 text-sm">{fmtDate(schedule.created_at)}</dd>
            </div>
            {templateVersion && (
              <div>
                <dt className="text-xs text-muted-foreground">Pipeline Version</dt>
                <dd className="mt-1 text-sm">v{templateVersion.version}</dd>
              </div>
            )}
            <div>
              <dt className="text-xs text-muted-foreground">Total Runs</dt>
              <dd className="mt-1 text-sm font-semibold">{runsQuery.data ? runsTotal : '-'}</dd>
            </div>
          </dl>
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section surface="bordered">
        <RunDAG
          pipelineYaml={pipelineYaml}
          steps={[]}
          selected={null}
          onSelectStep={() => {}}
        />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section title="Runs" surface="plain">
        {runsQuery.isError ? (
          <QueryErrorNotice message="Failed to load runs" error={runsQuery.error} onRetry={() => void runsQuery.refetch()} />
        ) : runsQuery.isLoading ? (
          <p className="py-4 text-sm text-muted-foreground">Loading…</p>
        ) : runsTotal === 0 ? (
          <p className="py-4 text-sm text-muted-foreground">
            {schedule?.schedule_type === 'immediate' ? 'Running…' : 'No runs yet.'}
          </p>
        ) : (
          <DataGrid
            data={runsQuery.data?.items ?? []}
            columns={runColumns}
            tableWidthMode="fill-last"
            rowHeight={44}
            classNames={{ footer: 'pt-3' }}
            pagination={{
              pageSize: RUNS_PAGE_SIZE,
              pageIndex: runsPageIndex,
              pageCount: Math.max(1, Math.ceil(runsTotal / RUNS_PAGE_SIZE)),
              onPageChange: setRunsPageIndex,
            }}
            footer={(table) => <DataGridPaginationBar table={table} totalCount={runsTotal} />}
          />
        )}
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section title="Pipeline YAML" surface="bordered">
        <pre className="overflow-x-auto text-xs leading-6 text-muted-foreground">{pipelineYaml || '(empty)'}</pre>
      </DetailBodyTemplate.Section>
    </DetailBodyTemplate>

    <DeleteScheduleDialog target={deleteTarget} onDeleted={() => navigate(`/projects/${projectId}/schedules`)} />
    <BackfillScheduleDialog schedule={backfillTarget} onClose={() => setBackfillTarget(null)} />
    </>
  )
}
