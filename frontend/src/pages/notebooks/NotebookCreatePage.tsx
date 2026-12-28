import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { Badge } from '@/components/ui/badge'
import { NotebookLaunchForm, type NotebookRuntime } from '@/features/notebooks/components/NotebookLaunchForm'
import { useCreateNotebook, useNotebookVolumes } from '@/features/notebooks/hooks'
import { useProjectId } from '@/features/projects/context'
import { useProjectSystemSettings } from '@/features/system/hooks'
import { errorMessage } from '@/lib/format'
import { useNavigate, useSearchParams } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { PageState } from '@/shared/components/PageState'
import { createCopy } from '@/lib/copy'

const RUNTIME_LABEL: Record<NotebookRuntime, string> = { k8s: 'Kubernetes', docker: 'Docker', baremetal: 'Bare-metal' }

export default function NotebookCreatePage() {
  const navigate = useNavigate()
  const projectId = useProjectId()
  const [searchParams] = useSearchParams()
  const preselectedVolume = searchParams.get('volume') ?? ''
  const listPath = `/projects/${projectId}/notebooks`

  const { mutateAsync: createNotebook, isPending: submitting, error: createError } = useCreateNotebook()
  const { data: allVolumes = [] } = useNotebookVolumes()
  const releasedVolumes = allVolumes.filter(v => v.status === 'released')

  // This Piper installation owns exactly one runtime (baremetal, docker, or
  // k8s) for direct in-process execution — the notebook always launches on it.
  // The form is built for that runtime, so it waits for the settings rather
  // than guessing one.
  const settingsQuery = useProjectSystemSettings()
  const systemSettings = settingsQuery.data

  async function handleSubmit(yaml: string, volumeId?: string) {
    await createNotebook({ yaml, volumeId })
    navigate(listPath)
  }

  const topBar = <PageTopBar left={<PageCrumbs items={[createCopy('Notebook', 'Launch').crumb]} />} />
  if (!systemSettings) {
    return <PageState query={settingsQuery} noun="system settings" template="data" topBar={topBar} />
  }
  const runtime: NotebookRuntime = systemSettings.runtime.type

  return (
    <DataBodyTemplate
      topBar={topBar}
      title={createCopy('Notebook', 'Launch').title}
      description={<Badge variant="secondary">{RUNTIME_LABEL[runtime]}</Badge>}
    >
      <NotebookLaunchForm
        runtime={runtime}
        namespaces={systemSettings.runtime.namespaces ?? []}
        releasedVolumes={releasedVolumes}
        preselectedVolume={preselectedVolume}
        onSubmit={(yaml, volumeId) => void handleSubmit(yaml, volumeId).catch(() => undefined)}
        submitting={submitting}
        error={createError ? errorMessage(createError) : undefined}
        onCancel={() => navigate(listPath)}
      />
    </DataBodyTemplate>
  )
}
