import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { memberColumns } from '@/features/access/memberColumns'
import { MemberDetailPanel } from '@/features/access/components/MemberDetailPanel'
import { useMembers, useRemoveMember } from '@/features/access/hooks'
import type { ProjectMember } from '@/features/access/types'
import { useCan } from '@/features/projects/access'
import { useProjectId } from '@/features/projects/context'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function MembersPageInner() {
  const projectId = useProjectId()
  const { open, close } = useSidePanel()
  const list = useListState()
  const query = useMembers(list.query)
  const removeMember = useRemoveMember()
  const can = useCan()
  const { target: removeTarget, open: removeOpen, error: actionError, requestDelete: requestRemove, cancel: cancelRemove, confirm: confirmRemoveTarget } = useDeleteTarget<ProjectMember>()

  function confirmRemove() {
    return confirmRemoveTarget(async t => {
      await removeMember.mutateAsync(t.user_id)
      void close()
    })
  }

  return (
    <>
      <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
        title="Project Members"
        description="Project-specific access for Piper user accounts."
      >
        <DataBodyTemplate.Body>
            <ResourceList
              list={list}
              query={query}
              columns={memberColumns}
              sorts={['username', 'role']}
              noun="project members"
              searchPlaceholder="Search members…"
              toolbarRight={can('POST /members') && <CreateButton verb="Add" noun="Member" to={`/projects/${projectId}/members/new`} />}
              onRowClick={member => open(<MemberDetailPanel userId={member.user_id} onRemove={requestRemove} />, { size: 520 })}
            />
        </DataBodyTemplate.Body>
      </DataBodyTemplate>

      <ConfirmDialog
        open={removeOpen}
        onCancel={cancelRemove}
        verb="Remove"
        noun="member"
        description={`${removeTarget?.username || 'This user'} will lose access to this project.`}
        error={actionError}
        pending={removeMember.isPending}
        onConfirm={() => void confirmRemove()}
      />
    </>
  )
}

export default function MembersPage() {
  return (
    <SidePanelProvider defaultSize={520} defaultMinSize={380} defaultMaxSize={900}>
      <MembersPageInner />
    </SidePanelProvider>
  )
}
