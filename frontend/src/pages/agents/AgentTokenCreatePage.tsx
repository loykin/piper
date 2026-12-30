import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { DataBodyTemplate, FormField, PageTopBar, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { Controller, useForm } from 'react-hook-form'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { PROJECT_ROLE_ITEMS } from '@/features/access/types'
import { NotAMemberHint } from '@/features/agent-tokens/components/NotAMemberHint'
import { ClientSnippets } from '@/features/agent-tokens/components/ClientSnippets'
import { mcpEndpoint, mcpServerName } from '@/features/agent-tokens/connect'
import { useCreateAgentToken } from '@/features/agent-tokens/hooks'
import type { AgentTokenCreated, CreateAgentTokenRequest } from '@/features/agent-tokens/types'
import { rolesUpTo, useMembershipRole } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import { createCopy } from '@/lib/copy'
import { errorMessage } from '@/lib/format'
import { useNavigate } from '@/lib/router'
import { warningNotice } from '@/shared/status'
import { CopyBlock } from '@/shared/components/CopyBlock'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

const tokenSchema = z.object({
  name: z.string().trim().min(1, 'Name is required.'),
  role: z.enum(['viewer', 'member', 'admin']),
  // Empty → the server's default lifetime.
  expiresInDays: z.string().trim().refine(
    value => value === '' || (/^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 365),
    'Enter a whole number of days from 1 to 365, or leave it empty.',
  ),
})

type TokenValues = z.infer<typeof tokenSchema>

const copy = createCopy('Token')

export default function AgentTokenCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()
  const create = useCreateAgentToken()
  // The secret lives only here: never in a URL, a query key or storage.
  // Leaving the page drops it (and the mutation, see useCreateAgentToken).
  const [created, setCreated] = useState<AgentTokenCreated | null>(null)
  const [submitError, setSubmitError] = useState('')
  // The server caps a token at the caller's membership role, not the role
  // a system admin acts with; no membership, no token.
  const membershipRole = useMembershipRole()
  const roles = rolesUpTo(membershipRole)
  const roleItems = PROJECT_ROLE_ITEMS.filter(item => roles.includes(item.value))
  const { control, register, handleSubmit, formState: { errors } } = useForm<TokenValues>({
    resolver: zodResolver(tokenSchema),
    defaultValues: { name: '', role: roles.includes('member') ? 'member' : 'viewer', expiresInDays: '' },
  })
  const connectPath = `/projects/${projectId}/agents?tab=connect`

  async function submit(values: TokenValues) {
    setSubmitError('')
    const request: CreateAgentTokenRequest = { name: values.name, role: values.role }
    if (values.expiresInDays) request.expires_in_days = Number(values.expiresInDays)
    try {
      setCreated(await create.mutateAsync(request))
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[{ label: 'Connect', to: connectPath }, copy.crumb]} />} />}
      title={created ? 'Token Created' : copy.title}
      description={created
        ? `"${created.agent_token.name}" is ready. Copy it now: you won't see this token again.`
        : 'A token lets an AI agent use this project\'s MCP endpoint as you, with at most the role you choose here.'}
    >
      {created ? (
        <DataBodyTemplate.Group layout="stacked" title="Your Token" description="Copy the token or one of the setups below into your AI client.">
          <div className="space-y-4">
            <p className={`p-3 text-xs ${warningNotice}`}>
              You won't see this token again. If you lose it, revoke it and create a new one.
            </p>
            <CopyBlock text={created.secret} label="Copy Token" />
            <ClientSnippets url={mcpEndpoint(window.location.origin, projectId)} name={mcpServerName(projectId)} token={created.secret} />
            <div className="flex justify-end">
              <Button size="sm" onClick={() => void navigate(connectPath)}>Done</Button>
            </div>
          </div>
        </DataBodyTemplate.Group>
      ) : membershipRole === null ? (
        <DataBodyTemplate.Group layout="stacked" title="Agent Token" description="A token acts as you, so it needs your membership in this project.">
          <div className="space-y-4">
            <NotAMemberHint className={`p-3 text-xs ${warningNotice}`} />
            <div className="flex justify-end">
              <Button size="sm" variant="outline" onClick={() => void navigate(connectPath)}>Back</Button>
            </div>
          </div>
        </DataBodyTemplate.Group>
      ) : (
        <DataBodyTemplate.Group layout="stacked" title="Agent Token" description="Name the token after the agent or machine that will use it.">
          <form className="space-y-3" noValidate onSubmit={handleSubmit(submit)}>
            <FormField label="Name" htmlFor="token-name" error={errors.name?.message}>
              <Input id="token-name" placeholder="laptop-claude-code" autoComplete="off" {...register('name')} />
            </FormField>
            <FormField
              label="Role"
              htmlFor="token-role"
              helperText="The most the agent may do. It never exceeds your membership role in this project, now or later."
            >
              <Controller
                name="role"
                control={control}
                render={({ field }) => (
                  <Select items={roleItems} value={field.value} onValueChange={field.onChange}>
                    <SelectTrigger id="token-role" className="h-8 w-44 text-sm"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {roleItems.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
                    </SelectContent>
                  </Select>
                )}
              />
            </FormField>
            <FormField
              label="Expires In (Days)"
              htmlFor="token-expiry"
              error={errors.expiresInDays?.message}
              helperText="1 to 365 days. Leave empty for the server's default."
            >
              <Input id="token-expiry" inputMode="numeric" className="w-44" {...register('expiresInDays')} />
            </FormField>
            <FormSubmitBar
              verb="Create"
              noun="Token"
              pending={create.isPending}
              error={submitError}
              onCancel={() => void navigate(connectPath)}
            />
          </form>
        </DataBodyTemplate.Group>
      )}
    </DataBodyTemplate>
  )
}
