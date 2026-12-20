import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider } from '@loykin/side-panel'
import { useProjectId } from '@/features/projects/context'
import { UploadsSection } from '@/features/uploads/components/UploadsSection'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

function UploadsPageInner() {
  const projectId = useProjectId()
  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['Data', 'Uploads']} />} />}
      title="Uploads"
      description="Named, write-once folders of files in this project. A model service serves one with from_upload."
    >
      <DataBodyTemplate.Body>
        <UploadsSection projectId={projectId} />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function UploadsPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <UploadsPageInner />
    </SidePanelProvider>
  )
}
