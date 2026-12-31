import { useMemo, useState } from 'react'
import { useProjectId } from '@/features/projects/context'
import { History, Power, Trash2 } from 'lucide-react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { scheduleColumns } from '@/features/schedules/columns'
import { ScheduleDetailPanel } from '@/features/schedules/components/ScheduleDetailPanel'
import { useSchedules, useToggleSchedule } from '@/features/schedules/hooks'
import { RowActions } from '@/shared/components/RowActions'
import type { DataGridColumnDef } from '@loykin/gridkit'
import type { Schedule } from '@/features/schedules/api'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { CreateButton } from '@/shared/components/CreateButton'
import { DeleteScheduleDialog } from '@/features/schedules/components/DeleteScheduleDialog'
import { BackfillScheduleDialog } from '@/features/schedules/components/BackfillScheduleDialog'
import { useCan } from '@/features/projects/access'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function WorkflowsPageInner() {
  const projectId = useProjectId()
  const can = useCan()
  const canToggle = can('PATCH /schedules/{id}')
  const canDelete = can('DELETE /schedules/{id}')
  const canBackfill = can('POST /schedules/{id}/backfill')
  const [backfillTarget, setBackfillTarget] = useState<Schedule | null>(null)
  const { open, close } = useSidePanel()
  const list = useListState()
  const query = useSchedules(list.query)
  const toggle = useToggleSchedule()
  const { mutate: toggleSchedule } = toggle
  const deleteTarget = useDeleteTarget<Schedule>()
  const { requestDelete } = deleteTarget

  const actionColumn: DataGridColumnDef<Schedule> = useMemo(() => ({
    id: 'actions',
    header: '',
    size: 112,
    cell: ({ row }) => {
      const s = row.original
      const isCron = s.schedule_type === 'cron'
      if (!isCron && !canDelete) return null
      return (
        <RowActions>
          {/* The toggle also shows the enabled state, so a role that cannot
              change it sees it disabled rather than not at all. */}
          {isCron && (
            <IconButton icon={<Power />} label={s.enabled ? 'Disable' : 'Enable'}
              disabled={!canToggle}
              onClick={(e) => {
                e.stopPropagation()
                toggleSchedule({ id: s.id, enabled: !s.enabled })
              }}
              className={s.enabled ? 'text-primary hover:bg-primary/10' : ''} />
          )}
          {isCron && canBackfill && (
            <IconButton icon={<History />} label="Backfill"
              onClick={(e) => {
                e.stopPropagation()
                setBackfillTarget(s)
              }} />
          )}
          {canDelete && (
            <IconButton icon={<Trash2 />} label="Delete"
              onClick={(e) => {
                e.stopPropagation()
                requestDelete(s)
              }}
              className="text-destructive hover:bg-destructive/10" />
          )}
        </RowActions>
      )
    },
  }), [toggleSchedule, requestDelete, canToggle, canDelete, canBackfill])

  const columns = useMemo(() => [...scheduleColumns, actionColumn], [actionColumn])

  return (
    <>
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Schedules"
      description="Manage cron and one-time pipeline schedules."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={columns}
          sorts={['name', 'next_run_at', 'last_run_at', 'max_runs']}
          noun="schedules"
          toolbarRight={can('POST /schedules') && <CreateButton noun="Schedule" to={`/projects/${projectId}/schedules/new`} />}
          mutations={[toggle]}
          onRowClick={row => open(<ScheduleDetailPanel id={row.id} />, { size: 560 })}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>

    <DeleteScheduleDialog target={deleteTarget} onDeleted={() => void close()} />
    <BackfillScheduleDialog schedule={backfillTarget} onClose={() => setBackfillTarget(null)} />
    </>
  )
}

export default function WorkflowsPage() {
  return (
    <SidePanelProvider defaultSize={560} defaultMinSize={420} defaultMaxSize={1000}>
      <WorkflowsPageInner />
    </SidePanelProvider>
  )
}
