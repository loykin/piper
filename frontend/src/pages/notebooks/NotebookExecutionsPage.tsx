import { useMemo, useState } from 'react'
import { Search } from 'lucide-react'
import { DataBodyTemplate, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, PageTopBar } from '@loykin/designkit'
import { DataGrid, DataGridPaginationBar } from '@loykin/gridkit'
import { FilterInput } from '@loykin/filter-input'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { useAuth, useIsSystemAdmin } from '@/features/auth/context'
import { useMembers, useUsers } from '@/features/access/hooks'
import { useCan } from '@/features/projects/access'
import { ExecutionDetailPanel } from '@/features/notebook-executions/components/ExecutionDetailPanel'
import { useExecutionPolicy, useNotebookExecutions, useUpdateExecutionPolicy } from '@/features/notebook-executions/hooks'
import type { ExecutionPolicy } from '@/features/notebook-executions/types'
import { getExecutionColumns } from '@/features/notebook-executions/columns'
import { buildActorNames } from '@/features/notebook-executions/actors'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useSearchParams } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { MutationErrors } from '@/shared/components/MutationErrors'

const PAGE_SIZE = 20
const POLICY_LABELS: Record<ExecutionPolicy, string> = {
  disabled: 'Disabled',
  approval_required: 'Approval Required',
  allowed: 'Allowed',
}

function NotebookExecutionsPageInner() {
  const { open } = useSidePanel()
  const [searchParams] = useSearchParams()
  const notebookFilter = searchParams.get('notebook')?.trim() || undefined
  const { capabilities } = useAuth()
  const isSystemAdmin = useIsSystemAdmin()
  const canSetPolicy = useCan()('PUT /notebook-execution-policy')
  const members = useMembers()
  // The user directory exists only with authentication on; trusted mode is
  // system admin without it.
  const users = useUsers(isSystemAdmin && capabilities?.user_directory === true)
  const actorNames = useMemo(() => buildActorNames(members.data, users.data), [members.data, users.data])
  const [pageIndex, setPageIndex] = useState(0)
  const [search, setSearch] = useState('')
  const query = useNotebookExecutions(PAGE_SIZE, pageIndex * PAGE_SIZE, notebookFilter)
  const policy = useExecutionPolicy()
  const updatePolicy = useUpdateExecutionPolicy()
  const rows = useMemo(() => {
    const values = query.data?.items ?? []
    const needle = search.trim().toLowerCase()
    if (!needle) return values
    return values.filter(item => [item.id, item.notebook_name, item.notebook_path, item.requested_by, item.status].some(value => value?.toLowerCase().includes(needle)))
  }, [query.data, search])
  const columns = useMemo(() => getExecutionColumns(actorNames), [actorNames])
  const total = query.data?.total ?? 0

  return <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['Development', 'MCP Executions']} />} />} title="MCP Executions" description={notebookFilter ? `Code AI clients ran on ${notebookFilter} through Piper's MCP endpoint. Review approvals, progress, results, and failures.` : "Code AI clients ran on notebook servers through Piper's MCP endpoint. Review approvals, progress, results, and failures."}>
    <DataBodyTemplate.Body>
      <DataBodyTemplate.Resource
        toolbarLeft={<div className="w-56"><FilterInput config={{ key: 'executionSearch', type: 'text', placeholder: 'Search current page…', display: { size: 'sm', leadingIcon: <Search /> } }} value={search} onChange={value => setSearch(typeof value === 'string' ? value : '')} /></div>}
        toolbarRight={<div className="flex items-center gap-2"><span className="text-xs text-muted-foreground">Execution Policy</span><Select value={policy.data?.mcp_policy ?? 'approval_required'} onValueChange={value => updatePolicy.mutate(value as ExecutionPolicy)} disabled={!canSetPolicy || policy.isLoading || updatePolicy.isPending}><SelectTrigger className="w-48"><SelectValue>{value => POLICY_LABELS[value as ExecutionPolicy] ?? String(value)}</SelectValue></SelectTrigger><SelectContent><SelectItem value="disabled">Disabled</SelectItem><SelectItem value="approval_required">Approval Required</SelectItem><SelectItem value="allowed">Allowed</SelectItem></SelectContent></Select></div>}
        notice={(query.isError || updatePolicy.isError) && (
          <>
            {query.isError && <QueryErrorNotice message="Failed to load MCP executions" error={query.error} onRetry={() => void query.refetch()} />}
            <MutationErrors of={[updatePolicy]} />
          </>
        )}
      >
        <DataGrid data={rows} columns={columns} emptyMessage={query.isError ? undefined : 'No MCP executions yet.'} tableWidthMode="fill-last" rowCursor onRowClick={execution => open(<ExecutionDetailPanel id={execution.id} actorNames={actorNames} />, { size: 580 })} pagination={{ pageSize: PAGE_SIZE, pageIndex, pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)), onPageChange: setPageIndex }} footer={table => <DataGridPaginationBar table={table} totalCount={total} />} />
      </DataBodyTemplate.Resource>
    </DataBodyTemplate.Body>
  </DataBodyTemplate>
}

export default function NotebookExecutionsPage() {
  return <SidePanelProvider defaultSize={580} defaultMinSize={420} defaultMaxSize={900}><NotebookExecutionsPageInner /></SidePanelProvider>
}
