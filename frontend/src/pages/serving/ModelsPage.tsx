import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider } from '@loykin/side-panel'
import { useProjectId } from '@/features/projects/context'
import { UploadsSection } from '@/features/uploads/components/UploadsSection'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

function ModelsPageInner() {
  const projectId = useProjectId()
  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Models"
      description="Models made outside Piper: upload one here, then deploy it as a service. A model a pipeline made is deployed from its run."
    >
      <DataBodyTemplate.Body>
        <UploadsSection projectId={projectId} />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}

export default function ModelsPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <ModelsPageInner />
    </SidePanelProvider>
  )
}
