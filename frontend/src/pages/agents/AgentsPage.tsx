import { useMemo, useState } from 'react'
import { Search } from 'lucide-react'
import { DataBodyTemplate, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, PageTopBar } from '@loykin/designkit'
import { DataGrid, DataGridPaginationBar } from '@loykin/gridkit'
import { FilterInput } from '@loykin/filter-input'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { useAuth, useIsSystemAdmin, useServerAuthenticates } from '@/features/auth/context'
import { useMembers, useUsers } from '@/features/access/hooks'
import { useCan, useMembershipRole, useProjectRole } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import { ExecutionDetailPanel } from '@/features/notebook-executions/components/ExecutionDetailPanel'
import { useExecutionPolicy, useNotebookExecutions, useUpdateExecutionPolicy } from '@/features/notebook-executions/hooks'
import type { ExecutionPolicy } from '@/features/notebook-executions/types'
import { getExecutionColumns } from '@/features/notebook-executions/columns'
import { buildActorNames } from '@/features/notebook-executions/actors'
import { agentTokenColumns } from '@/features/agent-tokens/columns'
import { AgentTokenDetailPanel } from '@/features/agent-tokens/components/AgentTokenDetailPanel'
import { ClientSnippets } from '@/features/agent-tokens/components/ClientSnippets'
import { mcpEndpoint, mcpServerName, NOT_A_MEMBER_HINT, TOKEN_PLACEHOLDER } from '@/features/agent-tokens/connect'
import { useAgentTokens, useRevokeAgentToken } from '@/features/agent-tokens/hooks'
import type { AgentToken } from '@/features/agent-tokens/types'
import { unavailablePage } from '@/nav'
import { useSearchParams } from '@/lib/router'
import { warningNotice } from '@/shared/status'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CopyBlock } from '@/shared/components/CopyBlock'
import { CreateButton } from '@/shared/components/CreateButton'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { useTextFilter } from '@/shared/hooks/useTextFilter'

const PAGE_SIZE = 20
const POLICY_LABELS: Record<ExecutionPolicy, string> = {
  disabled: 'Disabled',
  approval_required: 'Approval Required',
  allowed: 'Allowed',
}

function ExecutionsTab({ notebookFilter, onConnect }: { notebookFilter?: string; onConnect: () => void }) {
  const { open } = useSidePanel()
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

  return (
    <DataBodyTemplate.Resource
      toolbarLeft={<div className="w-56"><FilterInput config={{ key: 'executionSearch', type: 'text', placeholder: 'Search current page…', display: { size: 'sm', leadingIcon: <Search /> } }} value={search} onChange={value => setSearch(typeof value === 'string' ? value : '')} /></div>}
      toolbarRight={<div className="flex items-center gap-2"><span className="text-xs text-muted-foreground">Execution Policy</span><Select value={policy.data?.mcp_policy ?? 'approval_required'} onValueChange={value => updatePolicy.mutate(value as ExecutionPolicy)} disabled={!canSetPolicy || policy.isLoading || updatePolicy.isPending}><SelectTrigger className="w-48"><SelectValue>{value => POLICY_LABELS[value as ExecutionPolicy] ?? String(value)}</SelectValue></SelectTrigger><SelectContent><SelectItem value="disabled">Disabled</SelectItem><SelectItem value="approval_required">Approval Required</SelectItem><SelectItem value="allowed">Allowed</SelectItem></SelectContent></Select></div>}
      notice={(query.isError || updatePolicy.isError) && (
        <>
          {query.isError && <QueryErrorNotice message="Failed to load agent executions" error={query.error} onRetry={() => void query.refetch()} />}
          <MutationErrors of={[updatePolicy]} />
        </>
      )}
    >
      <DataGrid
        data={rows}
        columns={columns}
        emptyContent={!query.isError && (
          <div className="py-12 text-center">
            <p className="text-sm text-muted-foreground">No agent executions yet.</p>
            <p className="mt-1 text-xs text-muted-foreground/60">
              Connect an agent from the <button type="button" className="text-primary hover:underline" onClick={onConnect}>Access tab</button>.
            </p>
          </div>
        )}
        tableWidthMode="fill-last"
        rowCursor
        onRowClick={execution => open(<ExecutionDetailPanel id={execution.id} actorNames={actorNames} />, { size: 580 })}
        pagination={{ pageSize: PAGE_SIZE, pageIndex, pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)), onPageChange: setPageIndex }}
        footer={table => <DataGridPaginationBar table={table} totalCount={total} />}
      />
    </DataBodyTemplate.Resource>
  )
}

/** The endpoint and client setup: always; the token list where the server issues tokens. */
function AccessTab() {
  const projectId = useProjectId()
  const { capabilities } = useAuth()
  const authenticates = useServerAuthenticates()
  const createPath = `/projects/${projectId}/agents/tokens/new`
  // The token pages are gated in nav.ts (agent_tokens); without them the
  // tab never calls the token API.
  const tokensOffered = !unavailablePage(projectId, createPath, capabilities)
  const url = mcpEndpoint(window.location.origin, projectId)

  return (
    <>
      <DataBodyTemplate.Group
        layout="stacked"
        title="Connect an Agent"
        description={tokensOffered
          ? 'Create a token below, then add this project to your AI client with the setup for that client. The token is shown once, filled into the same setup.'
          : 'Add this project to your AI client with the setup for that client.'}
      >
        <div className="space-y-4">
          {!authenticates && (
            <p className={`p-3 text-xs ${warningNotice}`}>
              This server has no authentication: anyone who can reach it can use this endpoint, so the setup has no token.
            </p>
          )}
          {authenticates && !tokensOffered && (
            <p className={`p-3 text-xs ${warningNotice}`}>
              This server does not issue agent tokens, so agents cannot sign in to this endpoint.
            </p>
          )}
          <div className="space-y-1.5">
            <p className="text-xs font-medium">MCP Endpoint</p>
            <CopyBlock text={url} label="Copy Endpoint" />
          </div>
          {(tokensOffered || !authenticates) && (
            <ClientSnippets url={url} name={mcpServerName(projectId)} token={authenticates ? TOKEN_PLACEHOLDER : null} />
          )}
        </div>
      </DataBodyTemplate.Group>
      {tokensOffered && <AgentTokenList createPath={createPath} />}
    </>
  )
}

function AgentTokenList({ createPath }: { createPath: string }) {
  const { open, close } = useSidePanel()
  const can = useCan()
  const role = useProjectRole()
  // A token is held in the caller's own name, so creating one needs a
  // membership: a system admin who is not a member sees why instead.
  const isMember = useMembershipRole() !== null
  const query = useAgentTokens()
  const revoke = useRevokeAgentToken()
  const revokeTarget = useDeleteTarget<AgentToken>()
  const [nameFilter, setNameFilter] = useState('')
  const filtered = useTextFilter(query.data, nameFilter, token => token.name)
  // An admin sees every holder's tokens, anyone else only their own.
  const columns = useMemo(() => agentTokenColumns(role === 'admin'), [role])

  return (
    <>
      <DataBodyTemplate.Resource
        toolbarLeft={
          <div className="w-48">
            <FilterInput
              config={{ key: 'agentTokenSearch', type: 'text', placeholder: 'Search tokens…', display: { size: 'sm', leadingIcon: <Search /> } }}
              value={nameFilter}
              onChange={v => setNameFilter(typeof v === 'string' ? v : '')}
            />
          </div>
        }
        toolbarRight={!can('POST /agent-tokens') ? undefined : isMember
          ? <CreateButton noun="Token" to={createPath} />
          : <span className="text-xs text-muted-foreground">{NOT_A_MEMBER_HINT}</span>}
        notice={query.isError && <QueryErrorNotice message="Failed to load agent tokens" error={query.error} onRetry={() => void query.refetch()} />}
      >
        {/* Unpaged: the endpoint returns a holder's (or, for an admin, the
            project's) tokens in full, a short list. */}
        <DataGrid
          data={filtered}
          columns={columns}
          isLoading={query.isLoading}
          emptyContent={!query.isError && (
            <div className="py-12 text-center">
              <p className="text-sm text-muted-foreground">No agent tokens yet.</p>
              <p className="mt-1 text-xs text-muted-foreground/60">An agent signs in to the endpoint above with a token you create here.</p>
            </div>
          )}
          tableWidthMode="fill-last"
          rowHeight={44}
          rowCursor
          onRowClick={token => open(<AgentTokenDetailPanel id={token.id} onRevoke={revokeTarget.requestDelete} />, { size: 520 })}
        />
      </DataBodyTemplate.Resource>
      <ConfirmDialog
        open={revokeTarget.open}
        onCancel={revokeTarget.cancel}
        verb="Revoke"
        noun="agent token"
        description={`Agents using "${revokeTarget.target?.name ?? ''}" lose access at once. This cannot be undone.`}
        error={revokeTarget.error}
        pending={revoke.isPending}
        onConfirm={() => void revokeTarget.confirm(async token => {
          await revoke.mutateAsync(token.id)
          void close()
        })}
      />
    </>
  )
}

function AgentsPageInner() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? 'executions'
  const notebookFilter = searchParams.get('notebook')?.trim() || undefined
  const showTab = (tab: string) => setSearchParams({ ...Object.fromEntries(searchParams), tab }, { replace: true })

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={['Development', 'AI Agents']} />} />}
      title="AI Agents"
      description={notebookFilter
        ? `Notebook code that AI agents ran or asked to run on ${notebookFilter} through Piper's MCP endpoint.`
        : "Notebook code that AI agents ran or asked to run through Piper's MCP endpoint."}
      activeTab={activeTab}
      onTabChange={showTab}
    >
      <DataBodyTemplate.Tab id="executions" label="Executions">
        <ExecutionsTab notebookFilter={notebookFilter} onConnect={() => showTab('access')} />
      </DataBodyTemplate.Tab>
      <DataBodyTemplate.Tab id="access" label="Access">
        <AccessTab />
      </DataBodyTemplate.Tab>
    </DataBodyTemplate>
  )
}

export default function AgentsPage() {
  return <SidePanelProvider defaultSize={580} defaultMinSize={420} defaultMaxSize={900}><AgentsPageInner /></SidePanelProvider>
}
