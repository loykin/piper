import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { userColumns, userSorts } from '@/features/access/columns'
import { UserDetailPanel } from '@/features/access/components/UserDetailPanel'
import { useDeleteUser, useUsers } from '@/features/access/hooks'
import type { User } from '@/features/access/types'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { CreateButton } from '@/shared/components/CreateButton'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function UsersPageInner() {
  const { open, close } = useSidePanel()
  const list = useListState()
  const query = useUsers(list.query)
  const deleteUser = useDeleteUser()
  const { target: deleteTarget, open: deleteOpen, error: deleteError, requestDelete, cancel: cancelDelete, confirm: confirmDeleteTarget } = useDeleteTarget<User>()

  function confirmDelete() {
    return confirmDeleteTarget(async t => {
      await deleteUser.mutateAsync(t.id)
      void close()
    })
  }

  return (
    <>
      <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
        title="Users"
        description="System accounts and administrator access."
      >
        <DataBodyTemplate.Body>
            <ResourceList
              list={list}
              query={query}
              columns={userColumns}
              sorts={userSorts}
              noun="users"
              toolbarRight={<CreateButton noun="User" to="/users/new" />}
              onRowClick={user => open(<UserDetailPanel id={user.id} onDelete={requestDelete} />, { size: 520 })}
            />
        </DataBodyTemplate.Body>
      </DataBodyTemplate>

      <ConfirmDialog
        open={deleteOpen}
        onCancel={cancelDelete}
        verb="Delete"
        noun="user"
        description={deleteTarget?.pending
          ? `The request of ${deleteTarget.username} is removed. They can sign up again.`
          : `${deleteTarget?.username} will lose access immediately. This action cannot be undone.`}
        error={deleteError}
        pending={deleteUser.isPending}
        onConfirm={() => void confirmDelete()}
      />
    </>
  )
}

export default function UsersPage() {
  return (
    <SidePanelProvider defaultSize={520} defaultMinSize={380} defaultMaxSize={900}>
      <UsersPageInner />
    </SidePanelProvider>
  )
}
