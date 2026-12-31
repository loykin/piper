import { useNavigate } from '@/lib/router'
import { useCallback, useMemo, useState } from 'react'
import { DataBodyTemplate, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, PageTopBar } from '@loykin/designkit'
import type { DataGridColumnDef } from '@loykin/gridkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { FlaskConical, Power, RotateCw, Trash2 } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { credentialColumns } from '@/features/credentials/columns'
import {
  useCredentials,
  useDeleteCredential,
  usePatchCredential,
  useTestCredential,
} from '@/features/credentials/hooks'
import type { Credential, CredentialKind } from '@/features/credentials/types'
import { useCan } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import TestCredentialDialog from '@/features/credentials/components/TestCredentialDialog'
import { RowActions } from '@/shared/components/RowActions'
import { CredentialDetailPanel } from '@/features/credentials/components/CredentialDetailPanel'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'
import { KIND_LABELS, PROJECT_CREDENTIAL_KINDS } from '@/features/credentials/kinds'

const KINDS = [
  { value: 'all', label: 'All Kinds' },
  ...PROJECT_CREDENTIAL_KINDS.map(kind => ({ value: kind, label: KIND_LABELS[kind] })),
]

function CredentialsPageInner() {
  const { open, close } = useSidePanel()
  const projectId = useProjectId()
  const navigate = useNavigate()
  const list = useListState()
  const kind = list.filter('kind') as CredentialKind | ''
  const query = useCredentials({ ...list.query, kind: kind || undefined })
  const patchCredential = usePatchCredential()
  const deleteCredential = useDeleteCredential()
  const testCredential = useTestCredential()
  const can = useCan()
  const canTest = can('POST /credentials/{name}/test')
  const canRotate = can('POST /credentials/{name}/rotate')
  const canToggle = can('PATCH /credentials/{name}')
  const canDelete = can('DELETE /credentials/{name}')

  const rotate = useCallback(
    (credential: Credential) => void navigate(`/projects/${projectId}/credentials/${encodeURIComponent(credential.name)}/rotate`),
    [navigate, projectId],
  )
  const [testTarget, setTestTarget] = useState<Credential | null>(null)
  const deleteTarget = useDeleteTarget<Credential>()
  const { requestDelete } = deleteTarget

  // Enable/disable is reversible, so it runs without a confirmation.
  const toggle = useCallback((credential: Credential) => {
    patchCredential.mutate({ name: credential.name, patch: { enabled: credential.disabled } })
  }, [patchCredential])

  const columns = useMemo<DataGridColumnDef<Credential>[]>(() => [
    ...credentialColumns,
    ...(canTest || canRotate || canToggle || canDelete ? [{
      id: 'actions',
      header: '',
      meta: { minWidth: 190, align: 'right' },
      cell: ({ row }) => (
        <RowActions>
          {canTest && (
            <IconButton
              icon={<FlaskConical />}
              label="Test"
              onClick={e => { e.stopPropagation(); setTestTarget(row.original) }}
              disabled={row.original.disabled || !['git', 'slack', 'webhook'].includes(row.original.kind)}
            />
          )}
          {canRotate && (
            <IconButton
              icon={<RotateCw />}
              label="Rotate"
              onClick={e => { e.stopPropagation(); rotate(row.original) }}
              disabled={row.original.disabled}
            />
          )}
          {canToggle && (
            <IconButton
              icon={<Power />}
              label={row.original.disabled ? 'Enable' : 'Disable'}
              onClick={e => { e.stopPropagation(); toggle(row.original) }}
              className={row.original.disabled ? 'text-primary hover:bg-primary/10' : 'text-muted-foreground hover:bg-muted'}
            />
          )}
          {canDelete && (
            <IconButton
              icon={<Trash2 />}
              label="Delete"
              onClick={e => { e.stopPropagation(); requestDelete(row.original) }}
              className="text-destructive hover:bg-destructive/10"
            />
          )}
        </RowActions>
      ),
    } satisfies DataGridColumnDef<Credential>] : []),
  ], [canTest, canRotate, canToggle, canDelete, rotate, toggle, requestDelete])

  return (
    <>
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Credentials"
      description="Project-scoped credentials for workload env and Git source access."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={columns}
          sorts={['name', 'kind', 'endpoint', 'last_used_at', 'updated_at']}
          noun="credentials"
          filtered={!!kind}
          filters={
            <Select items={KINDS} value={kind || 'all'} onValueChange={value => list.setFilter('kind', value === 'all' ? '' : value ?? '')}>
              <SelectTrigger size="sm" className="w-36" aria-label="Kind"><SelectValue /></SelectTrigger>
              <SelectContent>{KINDS.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}</SelectContent>
            </Select>
          }
          toolbarRight={can('POST /credentials') && <CreateButton noun="Credential" to={`/projects/${projectId}/credentials/new`} />}
          mutations={[patchCredential]}
          onRowClick={credential => open(
            <CredentialDetailPanel
              name={credential.name}
              onTest={setTestTarget}
              onRotate={rotate}
              onToggle={toggle}
              onDelete={deleteTarget.requestDelete}
            />,
            { size: 480 },
          )}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
    {/*
      TestCredentialDialog/the ConfirmDialog below must
      render as siblings OUTSIDE <DataBodyTemplate>, not as children alongside
      <DataBodyTemplate.Body> — DataBodyTemplate only mounts children that are
      its own recognized sub-components (.Body/.Tab/.Group/...); a plain
      element placed directly beside .Body is silently dropped from the
      rendered tree even though the React state driving it updates normally.
    */}
    <TestCredentialDialog
      target={testTarget}
      testCredential={testCredential}
      onClose={() => setTestTarget(null)}
    />
    <ConfirmDialog
      open={deleteTarget.open}
      onCancel={deleteTarget.cancel}
      verb="Delete"
      noun="credential"
      description={`"${deleteTarget.target?.name}" and its encrypted values will be permanently removed.`}
      error={deleteTarget.error}
      pending={deleteCredential.isPending}
      onConfirm={() => void deleteTarget.confirm(async credential => {
        await deleteCredential.mutateAsync(credential.name)
        void close()
      })}
    />
    </>
  )
}

export default function CredentialsPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <CredentialsPageInner />
    </SidePanelProvider>
  )
}
