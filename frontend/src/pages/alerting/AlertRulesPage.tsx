import { useCallback, useMemo } from 'react'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { Power, Trash2 } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { alertRuleColumns } from '@/features/alerting/columns'
import { AlertRuleDetailPanel } from '@/features/alerting/components/AlertRuleDetailPanel'
import { useAlertRules, useDeleteAlertRule, usePatchAlertRule } from '@/features/alerting/hooks'
import type { AlertRule } from '@/features/alerting/types'
import { useCan } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { RowActions } from '@/shared/components/RowActions'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function AlertRulesPageInner() {
  const projectId = useProjectId()
  const { open, close } = useSidePanel()
  const list = useListState()
  const query = useAlertRules(list.query)
  const patch = usePatchAlertRule()
  const remove = useDeleteAlertRule()
  const can = useCan()
  const canToggle = can('PATCH /alert-rules/{id}')
  const canDelete = can('DELETE /alert-rules/{id}')
  const deleteTarget = useDeleteTarget<AlertRule>()
  const { requestDelete } = deleteTarget

  // Enable/disable is reversible, so it runs without a confirmation.
  const toggle = useCallback((rule: AlertRule) => {
    patch.mutate({ id: rule.id, request: { enabled: !rule.enabled } })
  }, [patch])

  const columns = useMemo<DataGridColumnDef<AlertRule>[]>(() => [
    ...alertRuleColumns,
    {
      id: 'status',
      header: 'Status',
      meta: { minWidth: 90 },
      cell: ({ row }) => row.original.enabled ? 'Enabled' : 'Disabled',
    },
    ...(canToggle || canDelete ? [{
      id: 'actions',
      header: '',
      meta: { minWidth: 90, align: 'right' },
      cell: ({ row }) => (
        <RowActions>
          {canToggle && (
            <IconButton
              icon={<Power />}
              label={row.original.enabled ? 'Disable' : 'Enable'}
              onClick={event => { event.stopPropagation(); toggle(row.original) }}
            />
          )}
          {canDelete && (
            <IconButton
              icon={<Trash2 />}
              label="Delete"
              className="text-destructive hover:bg-destructive/10"
              onClick={event => { event.stopPropagation(); requestDelete(row.original) }}
            />
          )}
        </RowActions>
      ),
    } satisfies DataGridColumnDef<AlertRule>] : []),
  ], [canToggle, canDelete, toggle, requestDelete])

  return (
    <>
      <DataBodyTemplate
        topBar={<PageTopBar left={<PageCrumbs />} />}
        title="Alert Rules"
        description="Project-scoped event and metric notifications."
      >
        <DataBodyTemplate.Body>
          <ResourceList
            list={list}
            query={query}
            columns={columns}
            sorts={['name', 'cooldown_seconds', 'last_success_at']}
            noun="alert rules"
            toolbarRight={can('POST /alert-rules') && <CreateButton noun="Alert Rule" to={`/projects/${projectId}/alert-rules/new`} />}
            mutations={[patch]}
            onRowClick={rule => open(
              <AlertRuleDetailPanel id={rule.id} onToggle={toggle} onDelete={deleteTarget.requestDelete} />,
              { size: 500 },
            )}
          />
        </DataBodyTemplate.Body>
      </DataBodyTemplate>
      {/* Must render outside <DataBodyTemplate> — it only mounts its own recognized sub-components (.Body/.Tab/...) as children; a plain sibling here is silently dropped. */}
      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun="alert rule"
        description={`"${deleteTarget.target?.name}" will be permanently removed.`}
        error={deleteTarget.error}
        pending={remove.isPending}
        onConfirm={() => void deleteTarget.confirm(async rule => {
          await remove.mutateAsync(rule.id)
          void close()
        })}
      />
    </>
  )
}

export default function AlertRulesPage() {
  return (
    <SidePanelProvider defaultSize={500} defaultMinSize={380} defaultMaxSize={800}>
      <AlertRulesPageInner />
    </SidePanelProvider>
  )
}
