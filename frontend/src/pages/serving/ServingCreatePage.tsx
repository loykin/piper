import { useLocation, useNavigate } from '@/lib/router'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { DeployForm } from '@/features/serving/components/DeployForm'
import { useProjectId } from '@/features/projects/context'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { createCopy } from '@/lib/copy'

export default function ServingCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()

  // A run's artifact or an uploaded model opens this page with the form's source in the address.
  const search = useLocation().search as Record<string, unknown>
  const from = (key: string) => String(search[key] ?? '')
  const source = search.upload !== undefined
    ? { modelSource: 'upload' as const, upload: from('upload') }
    : search.artifact !== undefined
      ? { pipeline: from('pipeline'), run: from('run'), step: from('step'), artifact: from('artifact') }
      : undefined
  const server = search.template === undefined ? { image: from('image') } : { templateKey: from('template') }

  function goToList() {
    void navigate(`/projects/${projectId}/serving`)
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[createCopy('Service', 'Deploy').crumb]} />} />}
      title={createCopy('Service', 'Deploy').title}
      description="Deploy a pipeline artifact or an uploaded model as a managed model serving endpoint."
    >
      <DeployForm source={source} server={server} onClose={goToList} onDeployed={goToList} />
    </DataBodyTemplate>
  )
}
