import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { federationMemberColumns } from '@/features/federation/columns'
import { FederationMemberDetailPanel } from '@/features/federation/components/FederationMemberDetailPanel'
import { useFederationMembers } from '@/features/federation/hooks'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function FederationMembersPageInner() {
  const { open } = useSidePanel()
  const list = useListState()
  const query = useFederationMembers(list.query)

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Federation Members"
      description="The Members this Home operates and whether each one is connected. A Member that is not connected cannot own new projects or serve its settings."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={federationMemberColumns}
          sorts={['id', 'enabled']}
          noun="Members"
          onRowClick={member => open(<FederationMemberDetailPanel id={member.id} />, { size: 480 })}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function FederationMembersPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <FederationMembersPageInner />
    </SidePanelProvider>
  )
}
