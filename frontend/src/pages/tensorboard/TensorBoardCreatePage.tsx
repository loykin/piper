import { useLocation, useNavigate } from '@/lib/router'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { StartTensorBoardForm } from '@/features/tensorboard/components/StartTensorBoardForm'
import { useProjectId } from '@/features/projects/context'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { createCopy } from '@/lib/copy'

const copy = createCopy('TensorBoard', 'Start')

export default function TensorBoardCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()

  // A run's artifact opens this page with itself in the address.
  const search = useLocation().search as Record<string, unknown>
  const from = (key: string) => String(search[key] ?? '')
  const source = search.artifact === undefined
    ? undefined
    : { pipeline: from('pipeline'), run: from('run'), step: from('step'), artifact: from('artifact') }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[copy.crumb]} />} />}
      title={copy.title}
      description="Look at the event files a run stored. It runs until you delete it."
    >
      <StartTensorBoardForm source={source} onClose={() => void navigate(`/projects/${projectId}/tensorboards`)} />
    </DataBodyTemplate>
  )
}
