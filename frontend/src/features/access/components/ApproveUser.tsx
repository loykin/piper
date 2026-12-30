import { useState } from 'react'
import { FormField, PanelTemplate, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { PanelGuard } from '@loykin/side-panel'
import { Button } from '@/components/ui/button'
import { useProjectContext } from '@/features/projects/context'
import { errorMessage } from '@/lib/format'
import { useApproveUser } from '../hooks'
import { PROJECT_ROLE_ITEMS, type ProjectRole, type User } from '../types'

const NO_PROJECT = ''

/** What an admin decides about somebody who signed up. */
export function ApproveUser({ user, onReject }: { user: User; onReject: () => void }) {
  const { projects } = useProjectContext()
  const approve = useApproveUser()
  const [project, setProject] = useState(NO_PROJECT)
  const [role, setRole] = useState<ProjectRole>('viewer')
  const items = [
    { value: NO_PROJECT, label: 'No project yet' },
    ...projects.map(p => ({ value: p.id, label: p.name || p.id })),
  ]
  return (
    <PanelTemplate.Section title="Awaiting Approval">
      <div className="space-y-3">
        <p className="text-sm text-muted-foreground">
          {user.username} asked for an account and cannot sign in yet.
        </p>
        <FormField label="Add to Project" htmlFor="approve-project">
          <Select items={items} value={project} onValueChange={value => setProject(value ?? NO_PROJECT)}>
            <SelectTrigger id="approve-project" size="sm"><SelectValue /></SelectTrigger>
            <PanelGuard>
              <SelectContent>
                {items.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
              </SelectContent>
            </PanelGuard>
          </Select>
        </FormField>
        {project !== NO_PROJECT && (
          <FormField label="Project Role" htmlFor="approve-role">
            <Select items={PROJECT_ROLE_ITEMS} value={role} onValueChange={value => { if (value) setRole(value) }}>
              <SelectTrigger id="approve-role" size="sm"><SelectValue /></SelectTrigger>
              <PanelGuard>
                <SelectContent>
                  {PROJECT_ROLE_ITEMS.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
                </SelectContent>
              </PanelGuard>
            </Select>
          </FormField>
        )}
        {approve.error && <p role="alert" className="text-sm text-destructive">{errorMessage(approve.error)}</p>}
        <div className="flex gap-2">
          <Button size="sm" disabled={approve.isPending} onClick={() => approve.mutate({ user, project, role })}>Approve</Button>
          <Button size="sm" variant="outline" disabled={approve.isPending} onClick={onReject}>Reject</Button>
        </div>
      </div>
    </PanelTemplate.Section>
  )
}
