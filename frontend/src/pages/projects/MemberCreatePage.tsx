import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  DataBodyTemplate,
  FormField,
  PageTopBar,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@loykin/designkit'
import { Controller, useForm } from 'react-hook-form'
import { z } from 'zod'
import { useIsSystemAdmin } from '@/features/auth/context'
import { useAddMember, useMemberCandidates } from '@/features/access/hooks'
import { useProjectId } from '@/features/projects/context'
import { Link, useNavigate } from '@/lib/router'
import { errorMessage } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { createCopy } from '@/lib/copy'
import { PROJECT_ROLE_ITEMS } from '@/features/access/types'
import { ResourcePicker } from '@/shared/components/ResourcePicker'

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
  const nobody = useMemberCandidates({ limit: 1 }).data?.total === 0
  const isSystemAdmin = useIsSystemAdmin()
  const [submitError, setSubmitError] = useState('')
  const {
    control,
    handleSubmit,
    formState: { errors },
  } = useForm<MemberValues>({
    resolver: zodResolver(memberSchema),
    defaultValues: { username: '', role: 'member' },
  })

  const listPath = `/projects/${projectId}/members`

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
            helperText={nobody ? <NoAccounts isSystemAdmin={isSystemAdmin} /> : undefined}
          >
            <Controller
              name="username"
              control={control}
              render={({ field }) => (
                <ResourcePicker
                  id="member-username"
                  noun="users"
                  useRows={useMemberCandidates}
                  choice={({ username }) => ({ value: username, label: username })}
                  value={field.value}
                  onChange={field.onChange}
                  placeholder="Select a user"
                  aria-invalid={!!errors.username}
                />
              )}
            />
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
            disabled={nobody}
            onCancel={() => void navigate(listPath)}
          />
        </form>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
