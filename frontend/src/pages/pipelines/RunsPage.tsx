import { useMemo } from 'react'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { runColumns } from '@/features/runs/columns'
import { RerunButton, RetryButton } from '@/features/runs/components/RunActionButtons'
import { RunDetailPanel } from '@/features/runs/components/RunDetailPanel'
import { useRuns, useRerunRun, useRetryRun } from '@/features/runs/hooks'
import { RowActions } from '@/shared/components/RowActions'
import type { Run } from '@/features/runs/api'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { useCan } from '@/features/projects/access'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function RunsPageInner() {
  const { open } = useSidePanel()
  const list = useListState({ defaultSort: '-started_at' })
  const query = useRuns(list.query)
  const rerun = useRerunRun()
  const retry = useRetryRun()
  const can = useCan()
  const canRerun = can('POST /runs/{id}/rerun')
  const canRetry = can('POST /runs/{id}/retry')

  const handleRerun = (run: Run) => {
    rerun.mutate(run.id, { onSuccess: result => open(<RunDetailPanel id={result.run_id} />, { size: 480 }) })
  }

  const actionColumn: DataGridColumnDef<Run> = {
    id: 'actions',
    header: '',
    meta: { minWidth: 140, align: 'right' },
    cell: ({ row }) => (
      <RowActions>
        {canRetry && (
          <RetryButton run={row.original} onClick={() => retry.mutate(row.original.id)} />
        )}
        {canRerun && (
          <RerunButton run={row.original} onClick={() => handleRerun(row.original)} />
        )}
      </RowActions>
    ),
  }

  const columns = useMemo(
    () => [...runColumns, ...(canRetry || canRerun ? [actionColumn] : [])],
    [canRetry, canRerun],
  )

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Runs"
      description="All pipeline run records. Each square in Steps represents one step's status."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={columns}
          sorts={['started_at', 'pipeline_name', 'name', 'status', 'id']}
          noun="runs"
          searchPlaceholder="Search pipeline, name or ID…"
          mutations={[rerun, retry]}
          onRowClick={row => open(<RunDetailPanel id={row.id} />, { size: 480 })}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function RunsPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={900}>
      <RunsPageInner />
    </SidePanelProvider>
  )
}
