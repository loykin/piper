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
import { NotAMemberHint } from '@/features/agent-tokens/components/NotAMemberHint'
import { ClientSnippets } from '@/features/agent-tokens/components/ClientSnippets'
import { mcpEndpoint, mcpServerName, TOKEN_PLACEHOLDER } from '@/features/agent-tokens/connect'
import { useAgentTokens, useRevokeAgentToken } from '@/features/agent-tokens/hooks'
import type { AgentToken } from '@/features/agent-tokens/types'
import { getRunRequestColumns } from '@/features/run-requests/columns'
import { RunRequestDetailPanel } from '@/features/run-requests/components/RunRequestDetailPanel'
import { useRunRequests } from '@/features/run-requests/hooks'
import { unavailablePage } from '@/nav'
import { useSearchParams } from '@/lib/router'
import { warningNotice } from '@/shared/status'
import { Switch } from '@/components/ui/switch'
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

/** Names of the people behind executions and run requests, by user id. */
function useActorNames() {
  const { capabilities } = useAuth()
  const isSystemAdmin = useIsSystemAdmin()
  const members = useMembers()
  // The user directory exists only with authentication on; trusted mode is
  // system admin without it.
  const users = useUsers(isSystemAdmin && capabilities?.user_directory === true)
  return useMemo(() => buildActorNames(members.data, users.data), [members.data, users.data])
}

/** The project's one execution policy, which both lists show. */
function usePolicy() {
  const canSet = useCan()('PUT /notebook-execution-policy')
  return { canSet, current: useExecutionPolicy(), update: useUpdateExecutionPolicy() }
}

function PolicySelect({ policy: { canSet, current, update } }: { policy: ReturnType<typeof usePolicy> }) {
  return (
    <div className="flex items-center gap-2">
      <span className="text-xs text-muted-foreground">Execution Policy</span>
      <Select value={current.data?.mcp_policy ?? 'approval_required'} onValueChange={value => update.mutate({ mcp_policy: value as ExecutionPolicy })} disabled={!canSet || current.isLoading || update.isPending}>
        <SelectTrigger className="w-48" aria-label="Execution Policy"><SelectValue>{value => POLICY_LABELS[value as ExecutionPolicy] ?? String(value)}</SelectValue></SelectTrigger>
        <SelectContent>
          {Object.entries(POLICY_LABELS).map(([value, label]) => <SelectItem key={value} value={value}>{label}</SelectItem>)}
        </SelectContent>
      </Select>
    </div>
  )
}

/** Whether agents may read what is in run artifacts; they always see names and sizes. */
function ArtifactContentsSwitch({ policy: { canSet, current, update } }: { policy: ReturnType<typeof usePolicy> }) {
  return (
    <label className="inline-flex items-center gap-2 text-xs text-muted-foreground" title="Off, agents see only the names and sizes of artifacts.">
      <Switch
        checked={current.data?.artifact_contents ?? true}
        onCheckedChange={checked => update.mutate({ artifact_contents: checked })}
        disabled={!canSet || current.isLoading || update.isPending}
      />
      Agents Read Artifact Contents
    </label>
  )
}

/** Runs of saved templates that agents asked for. */
function RunRequestsTab({ onConnect }: { onConnect: () => void }) {
  const { open } = useSidePanel()
  const actorNames = useActorNames()
  const policy = usePolicy()
  const [pageIndex, setPageIndex] = useState(0)
  const query = useRunRequests(PAGE_SIZE, pageIndex * PAGE_SIZE)
  const columns = useMemo(() => getRunRequestColumns(actorNames), [actorNames])
  const total = query.data?.total ?? 0
  return (
    <DataBodyTemplate.Resource
      toolbarRight={<div className="flex flex-wrap items-center gap-4"><ArtifactContentsSwitch policy={policy} /><PolicySelect policy={policy} /></div>}
      notice={(query.isError || policy.update.isError) && (
        <>
          {query.isError && <QueryErrorNotice message="Failed to load run requests" error={query.error} onRetry={() => void query.refetch()} />}
          <MutationErrors of={[policy.update]} />
        </>
      )}
    >
      <DataGrid
        data={query.data?.items ?? []}
        columns={columns}
        isLoading={query.isLoading}
        emptyContent={!query.isError && (
          <div className="py-12 text-center">
            <p className="text-sm text-muted-foreground">No agent has asked to run a pipeline yet.</p>
            <p className="mt-1 text-xs text-muted-foreground/60">
              Connect an agent from the <button type="button" className="text-primary hover:underline" onClick={onConnect}>Connect tab</button>.
            </p>
          </div>
        )}
        tableWidthMode="fill-last"
        rowCursor
        onRowClick={request => open(<RunRequestDetailPanel id={request.id} actorNames={actorNames} />, { size: 580 })}
        pagination={{ pageSize: PAGE_SIZE, pageIndex, pageCount: Math.max(1, Math.ceil(total / PAGE_SIZE)), onPageChange: setPageIndex }}
        footer={table => <DataGridPaginationBar table={table} totalCount={total} />}
      />
    </DataBodyTemplate.Resource>
  )
}

function ExecutionsTab({ notebookFilter, onConnect }: { notebookFilter?: string; onConnect: () => void }) {
  const { open } = useSidePanel()
  const actorNames = useActorNames()
  const [pageIndex, setPageIndex] = useState(0)
  const [search, setSearch] = useState('')
  const query = useNotebookExecutions(PAGE_SIZE, pageIndex * PAGE_SIZE, notebookFilter)
  const policy = usePolicy()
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
      toolbarRight={<PolicySelect policy={policy} />}
      notice={(query.isError || policy.update.isError) && (
        <>
          {query.isError && <QueryErrorNotice message="Failed to load agent executions" error={query.error} onRetry={() => void query.refetch()} />}
          <MutationErrors of={[policy.update]} />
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
              Connect an agent from the <button type="button" className="text-primary hover:underline" onClick={onConnect}>Connect tab</button>.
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
function ConnectTab() {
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
          : <NotAMemberHint className="text-xs text-muted-foreground" />}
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

/** A tab's label with how many of its newest page wait for an admin. */
function waitingLabel(label: string, items: { status: string }[] = []) {
  const waiting = items.filter(item => item.status === 'awaiting_approval').length
  return waiting > 0 ? `${label} (${waiting} Waiting)` : label
}

function AgentsPageInner() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? 'executions'
  const notebookFilter = searchParams.get('notebook')?.trim() || undefined
  // The first page of each tab, so what waits shows on the other one too.
  const executions = useNotebookExecutions(PAGE_SIZE, 0, notebookFilter)
  const requests = useRunRequests(PAGE_SIZE, 0)
  const showTab = (tab: string) => setSearchParams({ ...Object.fromEntries(searchParams), tab }, { replace: true })

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Agent Access"
      description={notebookFilter
        ? `Notebook code that AI agents ran or asked to run on ${notebookFilter} through Piper's MCP endpoint.`
        : "What AI agents ran or asked to run through Piper's MCP endpoint: notebook code and pipelines."}
      activeTab={activeTab}
      onTabChange={showTab}
    >
      <DataBodyTemplate.Tab id="executions" label={waitingLabel('Notebook Executions', executions.data?.items)}>
        <ExecutionsTab notebookFilter={notebookFilter} onConnect={() => showTab('connect')} />
      </DataBodyTemplate.Tab>
      <DataBodyTemplate.Tab id="runs" label={waitingLabel('Pipeline Runs', requests.data?.items)}>
        <RunRequestsTab onConnect={() => showTab('connect')} />
      </DataBodyTemplate.Tab>
      <DataBodyTemplate.Tab id="connect" label="Connect">
        <ConnectTab />
      </DataBodyTemplate.Tab>
    </DataBodyTemplate>
  )
}

export default function AgentsPage() {
  return <SidePanelProvider defaultSize={580} defaultMinSize={420} defaultMaxSize={900}><AgentsPageInner /></SidePanelProvider>
}
