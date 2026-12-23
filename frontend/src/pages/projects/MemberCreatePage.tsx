import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  DataBodyTemplate,
  FormField,
  Input,
  PageTopBar,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@loykin/designkit'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import { useIsSystemAdmin } from '@/features/auth/context'
import { useAddMember, useMemberCandidates } from '@/features/access/hooks'
import { useProjectId } from '@/features/projects/context'
import { Link, useNavigate } from '@/lib/router'
import { useAutoSelectSole } from '@/shared/hooks/useAutoSelectSole'
import { errorMessage } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { createCopy } from '@/lib/copy'
import { PROJECT_ROLE_ITEMS } from '@/features/access/types'

const memberSchema = z.object({
  username: z.string().trim().min(1, 'Username is required.'),
  role: z.enum(['viewer', 'member', 'admin']),
})

type MemberValues = z.infer<typeof memberSchema>

// Accounts are created on the system Users page, which only a system admin opens.
function NoAccounts({ isSystemAdmin }: { isSystemAdmin: boolean }) {
  return isSystemAdmin
    ? <>Every account is already a member. Create another in <Link to="/users" className="underline">System &gt; Users</Link>.</>
    : <>Every account is already a member. A system admin can create another in System &gt; Users.</>
}

export default function MemberCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()
  const addMember = useAddMember()
  const { data: candidates = [], isLoading: candidatesLoading } = useMemberCandidates()
  const isSystemAdmin = useIsSystemAdmin()
  const [submitError, setSubmitError] = useState('')
  const {
    control,
    handleSubmit,
    setValue,
    formState: { errors },
  } = useForm<MemberValues>({
    resolver: zodResolver(memberSchema),
    defaultValues: { username: '', role: 'member' },
  })

  const listPath = `/projects/${projectId}/members`

  const username = useWatch({ control, name: 'username' })
  useAutoSelectSole(
    candidates,
    username,
    candidate => candidate.username,
    v => setValue('username', v, { shouldValidate: true }),
  )
  const soleCandidate = candidates.length === 1 ? candidates[0].username : null

  async function submit(values: MemberValues) {
    setSubmitError('')
    try {
      await addMember.mutateAsync(values)
      void navigate(listPath)
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[createCopy('Member', 'Add').crumb]} />} />}
      title={createCopy('Member', 'Add').title}
      description="Grant an existing Piper account access to this project."
    >
      <DataBodyTemplate.Group
        layout="stacked"
        title="Project Access"
        description="Select an existing account and choose its project-specific role."
      >
        <form className="space-y-3" noValidate onSubmit={handleSubmit(submit)}>
          <FormField
            label="Username"
            htmlFor="member-username"
            error={errors.username?.message}
            helperText={!candidatesLoading && candidates.length === 0 ? <NoAccounts isSystemAdmin={isSystemAdmin} /> : undefined}
          >
            {soleCandidate ? (
              <Input id="member-username" value={soleCandidate} disabled readOnly />
            ) : (
              <Controller
                name="username"
                control={control}
                render={({ field }) => (
                  // value must never be '' here — see MLflowIntegrationForm.tsx's
                  // Credential Select for the full explanation. `field.value`
                  // starts as '' (RHF's defaultValue), and @base-ui/react's
                  // Select decides controlled-vs-uncontrolled on first render
                  // only; feeding it a value later that differs from that
                  // first-render sentinel desyncs its display from onValueChange,
                  // so a selection appears to take but Add Member submits
                  // nothing. `null` is Base UI's real "controlled, no value"
                  // sentinel.
                  <Select value={field.value || null} onValueChange={v => field.onChange(v ?? '')} disabled={candidatesLoading}>
                    <SelectTrigger id="member-username" size="sm" aria-invalid={!!errors.username}>
                      <SelectValue placeholder={candidatesLoading ? 'Loading users…' : 'Select a user'} />
                    </SelectTrigger>
                    <SelectContent>
                      {candidates.map(candidate => (
                        <SelectItem key={candidate.username} value={candidate.username}>
                          {candidate.username}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              />
            )}
          </FormField>
          <FormField
            label="Project Role"
            htmlFor="member-role"
            helperText="Viewer can inspect resources, Member can operate workloads, and Admin can manage project access."
          >
            <Controller
              name="role"
              control={control}
              render={({ field }) => (
                <Select
                  items={PROJECT_ROLE_ITEMS}
                  value={field.value}
                  onValueChange={field.onChange}
                >
                  <SelectTrigger id="member-role" className="h-8 w-44 text-sm">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {PROJECT_ROLE_ITEMS.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
                  </SelectContent>
                </Select>
              )}
            />
          </FormField>
          <FormSubmitBar
            verb="Add"
            noun="Member"
            pending={addMember.isPending}
            error={submitError}
            disabled={candidates.length === 0}
            onCancel={() => void navigate(listPath)}
          />
        </form>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
