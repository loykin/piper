import { useNavigate } from '@/lib/router'
import { useCallback, useMemo, useState } from 'react'
import { DataBodyTemplate, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, PageTopBar } from '@loykin/designkit'
import { DataGrid, DataGridPaginationBar, type DataGridColumnDef } from '@loykin/gridkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { FilterInput } from '@loykin/filter-input'
import { FlaskConical, Power, RotateCw, Search, Trash2 } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { credentialColumns } from '@/features/credentials/columns'
import {
  useCredentialsPaged,
  useDeleteCredential,
  usePatchCredential,
  useTestCredential,
} from '@/features/credentials/hooks'
import type { Credential, CredentialKind } from '@/features/credentials/types'
import { useCan } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import TestCredentialDialog from '@/features/credentials/components/TestCredentialDialog'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { RowActions } from '@/shared/components/RowActions'
import { CredentialDetailPanel } from '@/features/credentials/components/CredentialDetailPanel'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'

const PAGE_SIZE = 20

type KindFilter = 'all' | CredentialKind
function CredentialsPageInner() {
  const { open, close } = useSidePanel()
  const projectId = useProjectId()
  const navigate = useNavigate()
  const [pageIndex, setPageIndex] = useState(0)
  const credentialsQuery = useCredentialsPaged(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const data = useMemo(() => credentialsQuery.data?.items ?? [], [credentialsQuery.data])
  const total = credentialsQuery.data?.total ?? 0
  const patchCredential = usePatchCredential()
  const deleteCredential = useDeleteCredential()
  const testCredential = useTestCredential()
  const can = useCan()
  const canTest = can('POST /credentials/{name}/test')
  const canRotate = can('POST /credentials/{name}/rotate')
  const canToggle = can('PATCH /credentials/{name}')
  const canDelete = can('DELETE /credentials/{name}')

  const [kindFilter, setKindFilter] = useState<KindFilter>('all')
  const [nameFilter, setNameFilter] = useState('')
  const rotate = useCallback(
    (credential: Credential) => void navigate(`/projects/${projectId}/credentials/${encodeURIComponent(credential.name)}/rotate`),
    [navigate, projectId],
  )
  const [testTarget, setTestTarget] = useState<Credential | null>(null)
  const deleteTarget = useDeleteTarget<Credential>()
  const { requestDelete } = deleteTarget

  // Filters only the current page — neither the kind nor name filter is
  // server-side yet, so switching them can show fewer rows than this page's
  // total until paging to where matching rows land.
  const filtered = useMemo(() => {
    let rows = kindFilter === 'all' ? data : data.filter(item => item.kind === kindFilter)
    if (nameFilter.trim()) {
      const q = nameFilter.trim().toLowerCase()
      rows = rows.filter(item => item.name.toLowerCase().includes(q))
    }
    return rows
  }, [data, kindFilter, nameFilter])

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
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['Infrastructure', 'Credentials']} />} />}
      title="Credentials"
      description="Project-scoped credentials for workload env and Git source access."
    >
      <DataBodyTemplate.Body>
        <DataBodyTemplate.Resource
          toolbarLeft={
            <>
              <div className="w-48">
                <FilterInput
                  config={{
                    key: 'credentialSearch',
                    type: 'text',
                    placeholder: 'Search credentials…',
                    display: { size: 'sm', leadingIcon: <Search /> },
                  }}
                  value={nameFilter}
                  onChange={v => setNameFilter(typeof v === 'string' ? v : '')}
                />
              </div>
              <Select
                items={[
                  { value: 'all', label: 'All Kinds' },
                  { value: 'generic', label: 'Generic' },
                  { value: 'git', label: 'Git' },
                  { value: 'slack', label: 'Slack' },
                  { value: 'webhook', label: 'Webhook' },
                ]}
                value={kindFilter}
                onValueChange={value => setKindFilter((value ?? 'all') as KindFilter)}
              >
                <SelectTrigger size="sm" className="w-36">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">All Kinds</SelectItem>
                  <SelectItem value="generic">Generic</SelectItem>
                  <SelectItem value="git">Git</SelectItem>
                  <SelectItem value="slack">Slack</SelectItem>
                  <SelectItem value="webhook">Webhook</SelectItem>
                </SelectContent>
              </Select>
            </>
          }
          toolbarRight={can('POST /credentials') ? <CreateButton noun="Credential" to={`/projects/${projectId}/credentials/new`} /> : undefined}
          notice={(credentialsQuery.isError || patchCredential.isError) && (
            <>
              {credentialsQuery.isError && (
                <QueryErrorNotice
                  message="Failed to load credentials"
                  error={credentialsQuery.error}
                  onRetry={() => void credentialsQuery.refetch()}
                />
              )}
              <MutationErrors of={[patchCredential]} />
            </>
          )}
        >
          <DataGrid
            data={filtered}
            columns={columns}
            isLoading={credentialsQuery.isLoading}
            emptyMessage={credentialsQuery.isError ? undefined : 'No credentials yet.'}
            tableWidthMode="fill-last"
            rowCursor
            onRowClick={(credential) => open(
              <CredentialDetailPanel
                name={credential.name}
                onTest={setTestTarget}
                onRotate={rotate}
                onToggle={toggle}
                onDelete={deleteTarget.requestDelete}
              />,
              { size: 480 },
            )}
            classNames={{ footer: 'pt-3' }}
            pagination={{
              pageSize: PAGE_SIZE,
              pageIndex,
              pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)),
              onPageChange: setPageIndex,
            }}
            footer={(table) => <DataGridPaginationBar table={table} totalCount={total} />}
          />
        </DataBodyTemplate.Resource>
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
